// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package daemon

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/attestation"
)

// The operator's own trust data: --revocation-sets-dir and
// --certificates-dir, matterjs-server's flags. go-fabric's trust store keeps
// what a host adds in memory only, so both directories are read at every start
// and their files stay: removing a file removes what it said at the next
// start (docs/by_design.md, B32).

// loadRevocationSets installs every revocation set (*.json) of
// --revocation-sets-dir in store (loadRevocationSets,
// packages/matter-server/src/revocation-sets.ts:25-66 at 8ceddf9a). A file
// that holds no valid set is logged and skipped, the others stay in force. A
// directory or a file that cannot be read is an error: a mistyped path or a
// wrong mode would switch the revocation check off.
func loadRevocationSets(ctx context.Context, dir string, store *controller.TrustStore, log *slog.Logger) error {
	if dir == "" {
		return nil
	}
	names, err := trustFiles(ctx, dir, func(name string) bool { return strings.EqualFold(filepath.Ext(name), ".json") }, log)
	if err != nil {
		return fmt.Errorf("--revocation-sets-dir: %w", err)
	}
	files, entries, skipped := 0, 0, 0
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // a file of the operator's --revocation-sets-dir
		if err != nil {
			return fmt.Errorf("--revocation-sets-dir: %w", err)
		}
		report, err := store.InstallRevocationSet(data)
		switch {
		case errors.Is(err, attestation.ErrUnchecked):
			return fmt.Errorf("--revocation-sets-dir: %w", err)
		case err != nil:
			skipped++
			log.ErrorContext(ctx, "fabricserver.trust.revocation_set_skipped", slog.String("file", name), slog.Any("error", err))
			continue
		}
		files++
		entries += report.Entries
		log.InfoContext(ctx, "fabricserver.trust.revocation_set", slog.String("file", name),
			slog.Int("entries", report.Entries), slog.Int("serials", report.Serials), slog.Int("added", report.Added))
	}
	level := slog.LevelInfo
	if files == 0 {
		level = slog.LevelWarn
	}
	log.Log(ctx, level, "fabricserver.trust.revocation_sets", slog.String("dir", dir),
		slog.Int("files", files), slog.Int("entries", entries), slog.Int("skipped", skipped))
	return nil
}

// paaFile are the names --certificates-dir reads; the first group marks
// production roots (PAA_FILE,
// packages/matter-server/src/certificates.ts:15 at 8ceddf9a).
var paaFile = regexp.MustCompile(`(?i)^.+?(\.prod)?\.paa\.(der|pem)$`)

// loadCertificates trusts the Product Attestation Authority certificates of
// --certificates-dir: *.paa.der (one certificate) and *.paa.pem (one or more)
// as roots for tests, *.prod.paa.* as production ones (importCertificates,
// packages/matter-server/src/certificates.ts:33-107 at 8ceddf9a). A file is
// taken whole or not at all; one that is not is logged and skipped. A
// directory that cannot be read is logged only: without it the store trusts
// less, not more.
func loadCertificates(ctx context.Context, dir string, mode attestation.TrustMode, store *controller.TrustStore, log *slog.Logger) error {
	if dir == "" {
		return nil
	}
	names, err := trustFiles(ctx, dir, paaFile.MatchString, log)
	if err != nil {
		level := slog.LevelError
		// Asked of the path itself: on Windows the reading of a file as a
		// directory is ErrNotExist too.
		if _, statErr := os.Stat(dir); errors.Is(statErr, fs.ErrNotExist) {
			level = slog.LevelWarn
		}
		log.Log(ctx, level, "fabricserver.trust.certificates_unread", slog.String("dir", dir), slog.Any("error", err))
		return nil
	}
	l := paaLoader{mode: mode, store: store, log: log}
	files, skipped := 0, 0
	for _, name := range names {
		roots, err := readPAAFile(filepath.Join(dir, name))
		if err == nil {
			err = l.try(ctx, roots)
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			skipped++
			log.ErrorContext(ctx, "fabricserver.trust.certificate_skipped", slog.String("file", name), slog.Any("error", err))
			continue
		}
		if err := l.add(ctx, name, roots); err != nil {
			return fmt.Errorf("--certificates-dir: %s: %w", name, err)
		}
		files++
	}
	log.InfoContext(ctx, "fabricserver.trust.certificates", slog.String("dir", dir),
		slog.Int("files", files), slog.Int("certificates", len(l.taken)), slog.Int("skipped", skipped))
	return nil
}

// hostRoot is a certificate of --certificates-dir.
type hostRoot struct {
	der        []byte
	production bool
}

// paaLoader adds the certificates of a file to store once a second store,
// which holds the same, has taken every one of them.
type paaLoader struct {
	mode  attestation.TrustMode
	store *controller.TrustStore
	log   *slog.Logger
	// taken are the certificates store has from the files so far.
	taken []hostRoot
	// trial is the second store; nil when it has to be built from taken:
	// before the first file and after a refused one, of which it may hold a
	// part.
	trial *controller.TrustStore
}

// try reports whether the store would take every one of roots.
func (l *paaLoader) try(ctx context.Context, roots []hostRoot) error {
	if l.trial == nil {
		trial, err := buildTrust(l.mode, controller.TrustOptions{Logger: slog.New(slog.DiscardHandler)})
		if err != nil {
			return err
		}
		for _, r := range l.taken {
			if _, err := trial.AddPAA(ctx, r.der, r.production); err != nil {
				return err
			}
		}
		l.trial = trial
	}
	for i, r := range roots {
		if _, err := l.trial.AddPAA(ctx, r.der, r.production); err != nil {
			l.trial = nil
			return fmt.Errorf("certificate %d of %d: %w", i+1, len(roots), err)
		}
	}
	return nil
}

// add adds roots, the certificates of the file name, to the store.
func (l *paaLoader) add(ctx context.Context, name string, roots []hostRoot) error {
	for i, r := range roots {
		outcome, err := l.store.AddPAA(ctx, r.der, r.production)
		if err != nil {
			return fmt.Errorf("certificate %d of %d: %w", i+1, len(roots), err)
		}
		attrs := []slog.Attr{
			slog.String("file", name), slog.Int("certificate", i+1), slog.Int("of", len(roots)),
			slog.String("outcome", outcome.String()), slog.Bool("production", r.production),
		}
		if cert, err := x509.ParseCertificate(r.der); err == nil {
			attrs = append(attrs, slog.String("skid", hex.EncodeToString(cert.SubjectKeyId)), slog.String("subject", cert.Subject.String()))
		}
		l.log.LogAttrs(ctx, slog.LevelInfo, "fabricserver.trust.certificate", attrs...)
	}
	l.taken = append(l.taken, roots...)
	return nil
}

// readPAAFile is the certificates of a file paaFile names, not yet parsed.
func readPAAFile(path string) ([]hostRoot, error) {
	data, err := os.ReadFile(path) //nolint:gosec // a file of the operator's --certificates-dir
	if err != nil {
		return nil, err
	}
	m := paaFile.FindStringSubmatch(filepath.Base(path))
	production := m[1] != ""
	if strings.EqualFold(m[2], "der") {
		return []hostRoot{{der: data, production: production}}, nil
	}
	var roots []hostRoot
	for rest := data; ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		if block.Type == "CERTIFICATE" {
			roots = append(roots, hostRoot{der: block.Bytes, production: production})
		}
	}
	// pem.Decode passes over a block it cannot read: every BEGIN line has to
	// be a certificate's.
	if len(roots) == 0 || len(roots) != bytes.Count(data, []byte("-----BEGIN ")) {
		return nil, errors.New("not a PEM file of CERTIFICATE blocks only")
	}
	return roots, nil
}

// trustFiles is the names in dir that match, sorted; a directory or another
// thing that is no file is left out. Links are followed: a Kubernetes
// ConfigMap or Secret mounts its files as such. A file with another name is
// logged, at debug when it is hidden.
func trustFiles(ctx context.Context, dir string, match func(string) bool, log *slog.Logger) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		info, err := os.Stat(filepath.Join(dir, name))
		notFile := err == nil && !info.Mode().IsRegular()
		if match(name) && !notFile {
			names = append(names, name) // a link to nothing fails as it is read
			continue
		}
		level := slog.LevelInfo
		if notFile || strings.HasPrefix(name, ".") {
			level = slog.LevelDebug
		}
		log.Log(ctx, level, "fabricserver.trust.file_ignored", slog.String("dir", dir), slog.String("file", name))
	}
	return names, nil
}
