import { isMap, isSeq, parseDocument } from 'yaml';
import type { Node, YAMLMap, YAMLSeq } from 'yaml';

// One step of a workflow's YAML, cut out for editing and spliced back in place: the text around
// it (comments, layout, other steps) stays exactly as it was.

/** The step's node, where its text starts and ends, and its column (indent of its first line). */
const locate = (full: string, id: string) => {
  const doc = parseDocument(full);
  if (doc.errors.length) return undefined;
  const steps = doc.getIn(['spec', 'steps'], true);
  if (!isSeq(steps)) return undefined;
  const node = (steps as YAMLSeq).items.find((it) => isMap(it) && String((it as YAMLMap).get('id')) === id) as
    | Node
    | undefined;
  if (!node?.range) return undefined;
  const [start, end] = node.range;
  const col = start - (full.lastIndexOf('\n', start - 1) + 1);
  return { start, end, col };
};

/** The YAML of step id, or undefined when the workflow has no such step (or does not parse). */
export const stepYaml = (full: string, id: string): string | undefined => {
  const at = locate(full, id);
  if (!at) return undefined;
  const pad = ' '.repeat(at.col);
  return (
    full
      .slice(at.start, at.end)
      .replace(/\s+$/, '')
      .split('\n')
      .map((l, i) => (i > 0 && l.startsWith(pad) ? l.slice(at.col) : l))
      .join('\n') + '\n'
  );
};

/** Puts the edited step back in the workflow: the new workflow YAML and the step's (new) id. */
export const replaceStep = (full: string, id: string, text: string): { yaml?: string; id?: string; error?: string } => {
  const step = parseDocument(text);
  if (step.errors.length) return { error: step.errors[0].message };
  if (!isMap(step.contents)) return { error: 'a step is a map: id, name, run, observe, next...' };
  const at = locate(full, id);
  if (!at) return { error: `the workflow has no step ${id}` };
  const pad = ' '.repeat(at.col);
  const body = text
    .replace(/\s+$/, '')
    .split('\n')
    .map((l, i) => (i > 0 && l !== '' ? pad + l : l))
    .join('\n');
  // keep what followed the step's value (its line end) as it was
  const tail = full.slice(at.start, at.end).match(/\s*$/)?.[0] ?? '';
  return {
    yaml: full.slice(0, at.start) + body + tail + full.slice(at.end),
    id: String((step.contents as YAMLMap).get('id') ?? id),
  };
};
