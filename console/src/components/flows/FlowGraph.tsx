import type { FC } from 'react';

import type { State } from '../types';

// Left-to-right layout: each step sits in the column of its longest path from a first step;
// phases are boxes around their steps.
const W = 196;
const H = 70;
const GAP_X = 92;
const GAP_Y = 26;
const PAD = 20;
const LEFT = 56;
// room above the steps for the phase labels
const LABEL = 26;
// phase boxes: margin around their steps
const BOX = 14;

export type GraphStep = {
  id: string;
  name: string;
  /** What implements it, in words. */
  subtitle?: string;
  description?: string;
  phase?: string;
  /** Short facts shown under the name (approval, repeats, if...). */
  tags?: string[];
  /** Waits for a person or runs in another tool: drawn dashed. */
  dashed?: boolean;
  state?: State;
  /** The steps it follows. */
  after: { step: string; label?: string; title?: string }[];
  /** The stage it belongs to (stages are laid out one after the other). */
  stage?: number;
  /** A wait between stages (a person merging, a deployment): it comes first in its stage. */
  wait?: boolean;
};

type Edge = { from: string; to: string; label: string; title: string };

const short = (s: string, n: number) => (s.length > n ? `${s.slice(0, n - 1)}…` : s);

const layout = (steps: GraphStep[]) => {
  const ids = new Set(steps.map((s) => s.id));
  const edges: Edge[] = [];
  steps.forEach((s) =>
    s.after.forEach((a) => ids.has(a.step) && edges.push({ from: a.step, to: s.id, label: a.label ?? '', title: a.title ?? '' })),
  );
  // a later stage starts on an event, not after a step: its wait step (if any) leads to its first steps
  const stageOf = (id: string) => steps.find((s) => s.id === id)?.stage ?? 1;
  const stages = Array.from(new Set(steps.map((s) => s.stage ?? 1))).sort((a, b) => a - b);
  for (const st of stages.slice(1)) {
    const mine = steps.filter((s) => (s.stage ?? 1) === st);
    const wait = mine.find((s) => s.wait);
    if (!wait) continue;
    mine.filter((s) => s !== wait && !edges.some((e) => e.to === s.id && stageOf(e.from) === st))
      .forEach((s) => edges.push({ from: wait.id, to: s.id, label: '', title: '' }));
  }
  // phases in the flow's order (first appearance), each in its own block of columns
  const phases = Array.from(new Set(steps.map((s) => s.phase).filter((p): p is string => !!p)));
  // longest path from the first steps (a DAG), stages after stages, phases after phases
  const col = new Map<string, number>(steps.map((s) => [s.id, 0]));
  const atLeast = (id: string, c: number) => {
    if (c > (col.get(id) ?? 0)) {
      col.set(id, c);
      return true;
    }
    return false;
  };
  const maxCol = (pick: (s: GraphStep) => boolean) => Math.max(-1, ...steps.filter(pick).map((s) => col.get(s.id) ?? 0));
  let changed = true;
  for (let round = 0; changed && round <= steps.length * 4; round++) {
    changed = false;
    for (const e of edges) changed = atLeast(e.to, (col.get(e.from) ?? 0) + 1) || changed;
    stages.forEach((st, i) => {
      if (i === 0) return;
      const before = maxCol((s) => (s.stage ?? 1) < st);
      steps.filter((s) => (s.stage ?? 1) === st).forEach((s) => { changed = atLeast(s.id, before + 1) || changed; });
    });
    phases.forEach((ph, i) => {
      if (i === 0) return;
      const before = maxCol((s) => !!s.phase && phases.indexOf(s.phase) < i);
      steps.filter((s) => s.phase === ph).forEach((s) => { changed = atLeast(s.id, before + 1) || changed; });
    });
  }
  // rows: a step stays on the row of the step it follows (chains run straight), else the next free one
  const row = new Map<string, number>();
  const taken = new Map<number, Set<number>>();
  [...steps].sort((a, b) => (col.get(a.id) ?? 0) - (col.get(b.id) ?? 0)).forEach((s) => {
    const c = col.get(s.id) ?? 0;
    const preds = edges.filter((e) => e.to === s.id).map((e) => row.get(e.from)).filter((r): r is number => r !== undefined);
    let r = preds.length ? Math.min(...preds) : 0;
    const used = taken.get(c) ?? new Set<number>();
    while (used.has(r)) r++;
    used.add(r);
    taken.set(c, used);
    row.set(s.id, r);
  });
  const rows = Math.max(1, ...Array.from(row.values()).map((r) => r + 1));
  const columns = Math.max(1, ...Array.from(col.values()).map((c) => c + 1));
  const pos = new Map<string, { x: number; y: number }>();
  steps.forEach((s) => pos.set(s.id, { x: LEFT + (col.get(s.id) ?? 0) * (W + GAP_X), y: PAD + LABEL + (row.get(s.id) ?? 0) * (H + GAP_Y) }));
  // a start mark only where a stage starts (its first column): a step placed later without an edge
  // into it (after a loop) is not a start
  const stageStart = (st: number) => Math.min(...steps.filter((s) => (s.stage ?? 1) === st).map((s) => col.get(s.id) ?? 0));
  const firsts = steps
    .filter((s) => !edges.some((e) => e.to === s.id) && (col.get(s.id) ?? 0) === stageStart(s.stage ?? 1))
    .map((s) => s.id);
  const inner = rows * H + (rows - 1) * GAP_Y;
  return { edges, pos, col, firsts, width: LEFT + columns * (W + GAP_X), height: PAD + LABEL + inner + PAD };
};

type PhaseBox = { phase: string; x: number; y: number; w: number; h: number };

/** One box per phase and run of consecutive columns, around that phase's steps. */
const phaseBoxes = (steps: GraphStep[], pos: Map<string, { x: number; y: number }>, col: Map<string, number>) => {
  const boxes: PhaseBox[] = [];
  const phases = Array.from(new Set(steps.map((s) => s.phase).filter((p): p is string => !!p)));
  for (const phase of phases) {
    const mine = steps.filter((s) => s.phase === phase && pos.has(s.id));
    const cols = Array.from(new Set(mine.map((s) => col.get(s.id) ?? 0))).sort((a, b) => a - b);
    const runs: number[][] = [];
    cols.forEach((c) => {
      const run = runs[runs.length - 1];
      if (run && c === run[run.length - 1] + 1) run.push(c);
      else runs.push([c]);
    });
    for (const run of runs) {
      const ps = mine.filter((s) => run.includes(col.get(s.id) ?? -1)).map((s) => pos.get(s.id)!);
      const x = Math.min(...ps.map((p) => p.x)) - BOX;
      const y = Math.min(...ps.map((p) => p.y)) - BOX - LABEL + 6;
      boxes.push({
        phase,
        x,
        y,
        w: Math.max(...ps.map((p) => p.x)) + W + BOX - x,
        h: Math.max(...ps.map((p) => p.y)) + H + BOX - y,
      });
    }
  }
  return boxes;
};

const LINE = 'var(--pf-t--global--border--color--hover)';
const SUBTLE = 'var(--pf-t--global--text--color--subtle)';

// Green only for success (UI rule).
const STROKE: Partial<Record<State, string>> = {
  Succeeded: 'var(--pf-t--global--border--color--status--success--default)',
  Running: 'var(--pf-t--global--border--color--status--info--default)',
  Waiting: 'var(--pf-t--global--border--color--status--warning--default)',
  Failed: 'var(--pf-t--global--border--color--status--danger--default)',
};

const WORD: Record<State, string> = {
  Succeeded: 'Done',
  Running: 'Running',
  Waiting: 'Waiting',
  Failed: 'Failed',
  Pending: 'Not started',
  Skipped: 'Skipped',
};

type Props = {
  steps: GraphStep[];
  selected?: string;
  onSelect: (id: string) => void;
  /** Show each step's state (a run is shown). */
  states?: boolean;
};

export const FlowGraph: FC<Props> = ({ steps, selected, onSelect, states }) => {
  const g = layout(steps);
  return (
    <svg width={g.width} height={g.height} role="img" aria-label="Flow steps" style={{ display: 'block' }}>
      <defs>
        <marker id="ee-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
          <path d="M0,0 L10,5 L0,10 z" fill={LINE} />
        </marker>
      </defs>

      {phaseBoxes(steps, g.pos, g.col).map((b) => (
        <g key={`${b.phase}@${b.x}`}>
          <rect
            x={b.x}
            y={b.y}
            width={b.w}
            height={b.h}
            rx={10}
            fill="var(--pf-t--global--background--color--secondary--default)"
            stroke="var(--pf-t--global--border--color--default)"
            strokeDasharray="2 3"
          />
          <text x={b.x + 12} y={b.y + 17} fontSize={11} fontWeight={600} letterSpacing={0.6} fill={SUBTLE}>
            {b.phase.toUpperCase()}
          </text>
        </g>
      ))}

      {g.firsts.map((id) => {
        const p = g.pos.get(id);
        return p ? (
          <g key={`start-${id}`}>
            <circle cx={p.x - 36} cy={p.y + H / 2} r={7} fill="var(--pf-t--global--icon--color--regular)" />
            <line x1={p.x - 29} y1={p.y + H / 2} x2={p.x} y2={p.y + H / 2} stroke={LINE} markerEnd="url(#ee-arrow)" />
          </g>
        ) : null;
      })}

      {g.edges.map((e) => {
        const a = g.pos.get(e.from);
        const b = g.pos.get(e.to);
        if (!a || !b) return null;
        const x1 = a.x + W;
        const y1 = a.y + H / 2;
        const x2 = b.x;
        const y2 = b.y + H / 2;
        const dx = (x2 - x1) / 2;
        return (
          <g key={`${e.from}>${e.to}`}>
            <title>{e.title || e.label || 'next'}</title>
            <path d={`M${x1},${y1} C${x1 + dx},${y1} ${x2 - dx},${y2} ${x2},${y2}`} fill="none" stroke={LINE} markerEnd="url(#ee-arrow)" />
            {e.label && (
              <text x={(x1 + x2) / 2} y={(y1 + y2) / 2 - 6} textAnchor="middle" fontSize={11} fill={SUBTLE}>
                {short(e.label, 14)}
              </text>
            )}
          </g>
        );
      })}

      {steps.map((s) => {
        const p = g.pos.get(s.id);
        if (!p) return null;
        const isSel = s.id === selected;
        const state = states ? (s.state ?? 'Pending') : undefined;
        const line3 = [state ? WORD[state] : '', ...(s.tags ?? [])].filter(Boolean).join(' · ');
        return (
          <g key={s.id} data-step={s.id} onClick={() => onSelect(s.id)} style={{ cursor: 'pointer' }}>
            <title>{s.description || s.name}</title>
            <rect
              x={p.x}
              y={p.y}
              width={W}
              height={H}
              rx={8}
              fill="var(--pf-t--global--background--color--primary--default)"
              stroke={isSel ? 'var(--pf-t--global--border--color--clicked)' : (state && STROKE[state]) || 'var(--pf-t--global--border--color--default)'}
              strokeWidth={isSel ? 2.5 : state && STROKE[state] ? 2 : 1.2}
              strokeDasharray={s.dashed ? '6 3' : undefined}
            />
            <text x={p.x + 12} y={p.y + 22} fontSize={14} fontWeight={600} opacity={state === 'Skipped' ? 0.55 : 1}
              fill="var(--pf-t--global--text--color--regular)">
              {short(s.name, 24)}
            </text>
            <text x={p.x + 12} y={p.y + 41} fontSize={11} fill={SUBTLE}>
              {short(s.subtitle ?? '', 28)}
            </text>
            {line3 && (
              <text x={p.x + 12} y={p.y + 59} fontSize={11} fill="var(--pf-t--global--text--color--regular)">
                {short(line3, 30)}
              </text>
            )}
          </g>
        );
      })}
    </svg>
  );
};
