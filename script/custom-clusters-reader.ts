// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// The reader of matterjs-server's packages/custom-clusters, for go-fabric's
// script/extract-from-matter-js.ts --with, which calls the default export with
// its own functions. script/generate-custom-clusters.sh runs both.
//
// matterjs-server defines the clusters of the package with matter.js's
// decorators, and additions to standard clusters by appending to the models.
// The arguments are the package's register.ts as a bundle with the model as an
// external import, and its src directory. A cluster is a ClusterModel that
// Matter did not have before, an extension a child a standard cluster did not
// have before. What the source does not state stays out: the revision, the
// access of a command or event and the priority of an event would come from
// matter.js's fallbacks, not from the source.
import { ClusterModel, DatatypeModel, Matter } from "@matter/model";
import { readFileSync, readdirSync } from "node:fs";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";

// The extractor's functions, set by the default export.
let accessOut: any, conformanceOut: any, datatypeOut: any, eventPriority: any, fieldsOut: any, qualityOut: any, valueOut: any;

// excluded are the clusters whose definition go-fabric has from elsewhere.
const excluded = new Map([[0xfff1fc05, "UnitTesting: the id's definition is matter.js's, support/chip-testing"]]);

// statedAccess is the access an element states itself.
function statedAccess(m: any): any {
    return m.access === undefined || String(m.access) === "" ? undefined : accessOut(m.access);
}

function customAttributeOut(a: any): any {
    const effective = valueOut(a);
    delete effective.access;
    const access = statedAccess(a);
    if (access !== undefined) effective.access = access;
    const o: any = { id: a.id, name: a.name, type: effective.type };
    for (const k of ["access", "quality", "constraint"]) {
        // An empty constraint prints as "all".
        if (a[k] !== undefined && !a[k].isEmpty && String(a[k]) !== "") o[k] = String(a[k]);
    }
    return { ...o, effective };
}

function customCommandOut(c: any): any {
    const direction = c.isResponse ? "response" : "request";
    const effective: any = { direction };
    // A request without a response model is answered by a status, as the
    // element files write it for a standard one.
    if (c.isRequest) effective.response = c.responseModel?.name ?? "status";
    const conformance = conformanceOut(c.effectiveConformance);
    if (conformance !== undefined) effective.conformance = conformance;
    const access = statedAccess(c);
    if (access !== undefined) effective.access = access;
    const quality = qualityOut(c.effectiveQuality);
    if (quality !== undefined) effective.quality = quality;
    effective.fields = fieldsOut(c);
    return { id: c.id, name: c.name, direction, effective };
}

function customEventOut(e: any): any {
    const effective: any = {};
    const priority = eventPriority(e);
    if (priority !== undefined) effective.priority = priority;
    const conformance = conformanceOut(e.effectiveConformance);
    if (conformance !== undefined) effective.conformance = conformance;
    const access = statedAccess(e);
    if (access !== undefined) effective.access = access;
    const quality = qualityOut(e.effectiveQuality);
    if (quality !== undefined) effective.quality = quality;
    effective.fields = fieldsOut(e);
    return { id: e.id, name: e.name, effective };
}

// parentless are the datatypes the values name that have no parent: each once,
// by name, as matterjs-server's python generator hoists them
// (generate-python-clusters.ts:735-758 at 9df552b). A payload class is the
// element's own base, not a datatype.
function parentless(cluster: string, values: any[], payloads: any[]): any[] {
    const found = new Map<string, any>();
    const visit = (v: any) => {
        const base = v.operationalBase ?? v.base;
        if (base instanceof DatatypeModel && (base as any).parent === undefined) {
            const known = found.get(base.name);
            if (known === base) return;
            if (known !== undefined) throw new Error(`${cluster}: two datatypes named ${base.name}`);
            found.set(base.name, base);
        }
        if (v.effectiveMetatype === "array" && v.listEntry) visit(v.listEntry);
        if (v.effectiveMetatype === "object") members(v);
    };
    const members = (m: any) => {
        for (const f of m.members) if (f.tag === "field") visit(f);
    };
    values.forEach(visit);
    payloads.forEach(members);
    return [...found.values()];
}

const byID = (a: any, b: any) => a.id - b.id || a.name.localeCompare(b.name);
const byNameOf = (a: any, b: any) => a.name.localeCompare(b.name);

function customClusterOut(model: any): any {
    const isGlobal = (a: any) => a.id >= 0xfff0 && a.id <= 0xffff;
    const attributes = [...model.attributes].filter((a: any) => !isGlobal(a));
    const o: any = { id: model.id, name: model.name };
    // Only a ClusterRevision of its own states a revision; the model's getter
    // answers 1 without one (packages/model/src/models/ClusterModel.ts:154-161
    // at 2fc8945be).
    if ([...model.children].some((c: any) => c.tag === "attribute" && c.id === 0xfffd)) o.revision = model.revision;
    o.attributes = attributes.map(customAttributeOut).sort(byID);
    o.commands = [...model.commands].map(customCommandOut).sort(byID);
    o.events = [...model.events].map(customEventOut).sort(byID);
    o.features = [...model.features]
        .map((f: any) => {
            const bit = f.constraint === undefined ? undefined : Number(`${f.constraint}`);
            if (!Number.isInteger(bit)) throw new Error(`${model.name}: feature ${f.name} states no bit`);
            const effective: any = {};
            if (f.title !== undefined) effective.title = f.title;
            const conformance = conformanceOut(f.effectiveConformance);
            if (conformance !== undefined) effective.conformance = conformance;
            return { name: f.name, bit, effective };
        })
        .sort((a: any, b: any) => a.bit - b.bit);
    o.datatypes = parentless(model.name, attributes, [...model.commands, ...model.events]).map(datatypeOut).sort(byNameOf);
    return o;
}

// placeIn finds the lines of one definition in the sources: from the first
// decorator of the class whose line opens matches, since the revision and the
// features stand in decorators of their own above it, to the next line that end
// matches; what the block begins with is a decorator or the line itself. The definitions come from the
// model; the text is searched for the line numbers alone.
function placeIn(sources: string, dir: string, opens: RegExp, end: RegExp): { path: string; lines: string } {
    const found: { path: string; lines: string }[] = [];
    for (const name of readdirSync(join(sources, dir)).sort()) {
        const text = readFileSync(join(sources, dir, name), "utf8");
        const m = opens.exec(text);
        if (m === null) continue;
        const lines = text.split("\n");
        let first = text.slice(0, m.index).split("\n").length;
        const last = lines.findIndex((line, i) => i >= first && end.test(line));
        for (let i = first - 1; i > 0 && lines[i - 1].trim() !== "" && !lines[i - 1].trimEnd().endsWith("*/"); i--) {
            if (lines[i - 1].startsWith("@")) first = i;
        }
        if (last < 0) throw new Error(`${name}:${first}: no end of the definition`);
        found.push({ path: `packages/custom-clusters/src/${dir}/${name}`, lines: `${first}-${last + 1}` });
    }
    if (found.length !== 1) throw new Error(`${opens}: in ${found.length} files of ${dir}, want one`);
    return found[0];
}

export default async function customClusters(reader: any, args: string[]): Promise<any> {
    ({ accessOut, conformanceOut, datatypeOut, eventPriority, fieldsOut, qualityOut, valueOut } = reader);
    const [bundle, sources] = args.map(a => resolve(a));
    const children = (Matter as any).children;
    const known = new Set<any>(children);
    const before = new Map<any, Set<any>>();
    for (const c of known) if (c instanceof ClusterModel) before.set(c, new Set((c as any).children));
    await import(pathToFileURL(bundle).href);

    const clusters: any[] = [];
    for (const c of children) {
        if (known.has(c)) continue;
        if (!(c instanceof ClusterModel)) throw new Error(`${c.name}: a ${c.tag} beside the clusters`);
        if (excluded.has((c as any).id)) continue;
        const o = customClusterOut(c);
        const at = placeIn(sources, "clusters", new RegExp(`^@cluster\\(0x0*${o.id.toString(16)}\\)`, "im"), /^}$/);
        clusters.push({ ...o, source: at });
    }
    clusters.sort(byID);

    const extensions: any[] = [];
    for (const [c, had] of before) {
        const added = c.children.filter((x: any) => !had.has(x));
        if (!added.length) continue;
        const of = (tag: string) => added.filter((x: any) => x.tag === tag);
        const o: any = {
            id: c.id,
            name: c.name,
            attributes: of("attribute").map(customAttributeOut).sort(byID),
            commands: of("command").map(customCommandOut).sort(byID),
            datatypes: of("datatype").map(datatypeOut).sort(byNameOf),
        };
        if (added.length !== o.attributes.length + o.commands.length + o.datatypes.length) {
            throw new Error(`${c.name}: an addition that is no attribute, command or datatype`);
        }
        const at = placeIn(sources, "extensions", new RegExp(`^clusterExtension\\(\\s*${c.name}\\.id,`, "m"), /^\]?\);$/);
        extensions.push({ ...o, source: at });
    }
    extensions.sort(byID);
    return { matterCommit: reader.sourceCommit, clusters, extensions };
}
