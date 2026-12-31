// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package client

import (
	"errors"
	"fmt"
	neturl "net/url"
)

// dialError is the error of a dial to url. It names the address without the
// query, the user and the fragment, any of which may carry a token, and wraps
// the cause without the *url.Error around it, whose text is the whole URL.
func dialError(url string, err error) error {
	for u := (*neturl.Error)(nil); errors.As(err, &u); {
		err = u.Err
	}
	u, perr := neturl.Parse(url)
	if perr != nil {
		return fmt.Errorf("client: the URL does not parse: %w", err)
	}
	at := neturl.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}
	return fmt.Errorf("client: dial %s: %w", at.String(), err)
}
