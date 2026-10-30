import { Document, isMap, isSeq, parse, parseDocument } from 'yaml';
import type { YAMLMap, YAMLSeq } from 'yaml';

import type { FlowStep, WorkflowSpec } from './api';

// Graphical edits of a workflow, applied to its YAML document: comments and layout of what is
// not edited are kept.

const OUT = { lineWidth: 0, flowCollectionPadding: false } as const;

/** The workflow's spec as the YAML says it now (undefined while it does not parse). */
export const parseSpec = (full: string): WorkflowSpec | undefined => {
  try {
    const o = parse(full) as { spec?: WorkflowSpec } | null;
    return o?.spec && typeof o.spec === 'object' ? o.spec : undefined;
  } catch {
    return undefined;
  }
};

const empty = (v: unknown) =>
  v === undefined ||
  v === null ||
  v === '' ||
  (Array.isArray(v) && v.length === 0) ||
  (typeof v === 'object' && !Array.isArray(v) && Object.keys(v as object).length === 0);

/** Applies change to the document of full; returns the new YAML (full when it does not parse). */
const apply = (full: string, change: (doc: Document) => void): string => {
  const doc = parseDocument(full);
  if (doc.errors.length) return full;
  change(doc);
  return doc.toString(OUT);
};

const node = (doc: Document, value: unknown, flow = true) => doc.createNode(value, { flow });

const steps = (doc: Document): YAMLSeq => {
  let s = doc.getIn(['spec', 'steps'], true);
  if (!isSeq(s)) {
    doc.setIn(['spec', 'steps'], doc.createNode([]));
    s = doc.getIn(['spec', 'steps'], true);
  }
  return s as YAMLSeq;
};

const stepIndex = (doc: Document, id: string) =>
  steps(doc).items.findIndex((it) => isMap(it) && String((it as YAMLMap).get('id')) === id);

const stepNode = (doc: Document, id: string) => {
  const i = stepIndex(doc, id);
  return i < 0 ? undefined : (steps(doc).items[i] as YAMLMap);
};

/** A step id not used yet, from base. */
export const freeId = (spec: WorkflowSpec | undefined, base: string) => {
  const slug =
    base
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, '-')
      .replace(/^-+|-+$/g, '') || 'step';
  const used = new Set((spec?.steps ?? []).map((s) => s.id));
  if (!used.has(slug)) return slug;
  let n = 2;
  while (used.has(`${slug}-${n}`)) n++;
  return `${slug}-${n}`;
};

/**
 * Adds a step. After a selected step, it is inserted: the selected step's default transition
 * now leads to the new step, which leads where that transition went.
 */
export const addStep = (full: string, step: FlowStep, after?: string): string =>
  apply(full, (doc) => {
    const s = { ...step };
    const prev = after ? stepNode(doc, after) : undefined;
    if (prev) {
      let next: unknown = prev.get('next', true);
      if (!isSeq(next)) {
        prev.set('next', doc.createNode([]));
        next = prev.get('next', true);
      }
      const items = (next as YAMLSeq).items as YAMLMap[];
      const dflt = items.find((t) => isMap(t) && !t.get('when'));
      if (dflt) {
        s.next = [{ to: String(dflt.get('to')) }];
        dflt.set('to', s.id);
      } else {
        (next as YAMLSeq).add(node(doc, { to: s.id }));
      }
    }
    const n = doc.createNode(s) as YAMLMap;
    // small maps on one line, like the samples
    for (const k of ['run', 'observe', 'gate', 'state', 'record']) {
      const v = n.get(k, true);
      if (isMap(v)) (v as YAMLMap).flow = true;
    }
    const nx = n.get('next', true);
    if (isSeq(nx)) (nx as YAMLSeq).items.forEach((t) => isMap(t) && ((t as YAMLMap).flow = true));
    steps(doc).add(n);
  });

/** Removes a step and the transitions that lead to it. */
export const removeStep = (full: string, id: string): string =>
  apply(full, (doc) => {
    const i = stepIndex(doc, id);
    if (i < 0) return;
    steps(doc).items.splice(i, 1);
    for (const it of steps(doc).items) {
      const next = isMap(it) ? (it as YAMLMap).get('next', true) : undefined;
      if (isSeq(next)) {
        const seq = next as YAMLSeq;
        seq.items = seq.items.filter((t) => !(isMap(t) && String((t as YAMLMap).get('to')) === id));
        if (seq.items.length === 0) (it as YAMLMap).delete('next');
      }
    }
    if (doc.getIn(['spec', 'start']) === id) doc.deleteIn(['spec', 'start']);
  });

/** Sets (or, when empty, removes) a field of a step; path is below the step. */
export const setStepField = (full: string, id: string, path: (string | number)[], value: unknown): string =>
  apply(full, (doc) => {
    const i = stepIndex(doc, id);
    if (i < 0) return;
    const at = ['spec', 'steps', i, ...path];
    if (empty(value)) {
      doc.deleteIn(at);
      // drop parents left empty (run: {} after its last ref)
      for (let k = at.length - 1; k > 3; k--) {
        const parent = doc.getIn(at.slice(0, k), true);
        if ((isMap(parent) || isSeq(parent)) && (parent as YAMLMap).items.length === 0) doc.deleteIn(at.slice(0, k));
        else break;
      }
      return;
    }
    doc.setIn(at, typeof value === 'object' ? node(doc, value) : value);
  });

/** Renames a step and the transitions and start that use its id. */
export const renameStep = (full: string, id: string, to: string): string =>
  apply(full, (doc) => {
    const n = stepNode(doc, id);
    if (!n || !to) return;
    n.set('id', to);
    for (const it of steps(doc).items) {
      const next = isMap(it) ? (it as YAMLMap).get('next', true) : undefined;
      if (isSeq(next)) {
        (next as YAMLSeq).items.forEach((t) => {
          if (isMap(t) && String((t as YAMLMap).get('to')) === id) (t as YAMLMap).set('to', to);
        });
      }
    }
    if (doc.getIn(['spec', 'start']) === id) doc.setIn(['spec', 'start'], to);
  });

/** Adds a transition from one step to another (unless it exists). */
export const connect = (full: string, from: string, to: string): string =>
  apply(full, (doc) => {
    const n = stepNode(doc, from);
    if (!n || from === to) return;
    let next: unknown = n.get('next', true);
    if (!isSeq(next)) {
      n.set('next', doc.createNode([]));
      next = n.get('next', true);
    }
    const seq = next as YAMLSeq;
    if (seq.items.some((t) => isMap(t) && String((t as YAMLMap).get('to')) === to)) return;
    // a second transition needs a condition to be told apart: start it as one to fill in
    const t = seq.items.length ? { to, when: 'true' } : { to };
    seq.add(node(doc, t));
  });

/** Sets (or removes) a field of the workflow's spec. */
export const setSpecField = (full: string, path: (string | number)[], value: unknown): string =>
  apply(full, (doc) => {
    const at = ['spec', ...path];
    if (empty(value)) doc.deleteIn(at);
    else doc.setIn(at, typeof value === 'object' ? node(doc, value) : value);
  });

/** Adds engines the workflow does not declare yet (by name). */
export const ensureEngines = (full: string, engines: WorkflowSpec['engines']): string =>
  apply(full, (doc) => {
    for (const [name, e] of Object.entries(engines)) {
      if (!doc.hasIn(['spec', 'engines', name])) doc.setIn(['spec', 'engines', name], node(doc, e));
    }
  });
