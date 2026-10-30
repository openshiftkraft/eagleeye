import type { FC } from 'react';

import type { FlowStep, WorkflowSpec } from './api';

// Top-to-bottom layout: each step sits on the layer of its longest path from the start;
// transitions back to an earlier step (fix, changes requested) loop round on the right.
const W = 230;
const H = 66;
const GAP_X = 36;
const GAP_Y = 54;
const PAD = 24;
const TOP = 44;

type Edge = { from: string; to: string; label: string; back: boolean };

const short = (s: string, n = 34) => (s.length > n ? `${s.slice(0, n - 1)}…` : s);

const layout = (steps: FlowStep[], start: string) => {
  const byId = new Map(steps.map((s) => [s.id, s]));
  const edges: Edge[] = [];
  // back edges: to a step on the current DFS path
  const state = new Map<string, 'open' | 'done'>();
  const back = new Set<string>();
  const dfs = (id: string) => {
    state.set(id, 'open');
    for (const n of byId.get(id)?.next ?? []) {
      if (!byId.has(n.to)) continue;
      if (state.get(n.to) === 'open') back.add(`${id}>${n.to}`);
      else if (!state.has(n.to)) dfs(n.to);
    }
    state.set(id, 'done');
  };
  if (byId.has(start)) dfs(start);
  steps.forEach((s) => !state.has(s.id) && dfs(s.id));
  steps.forEach((s) =>
    (s.next ?? []).forEach((n) => {
      if (byId.has(n.to)) {
        edges.push({ from: s.id, to: n.to, label: n.label || n.when || '', back: back.has(`${s.id}>${n.to}`) });
      }
    }),
  );

  // longest path over forward edges, in step order (a DAG once back edges are out)
  const layer = new Map<string, number>();
  const reachable = new Set<string>();
  const mark = (id: string) => {
    if (reachable.has(id)) return;
    reachable.add(id);
    edges.filter((e) => e.from === id && !e.back).forEach((e) => mark(e.to));
  };
  if (byId.has(start)) mark(start);
  let changed = true;
  steps.forEach((s) => reachable.has(s.id) && layer.set(s.id, 0));
  while (changed) {
    changed = false;
    for (const e of edges) {
      if (e.back || !reachable.has(e.from)) continue;
      const l = (layer.get(e.from) ?? 0) + 1;
      if (l > (layer.get(e.to) ?? -1) && l <= steps.length) {
        layer.set(e.to, l);
        changed = true;
      }
    }
  }
  const last = Math.max(-1, ...Array.from(layer.values()));
  steps.forEach((s) => !layer.has(s.id) && layer.set(s.id, last + 1)); // unreached

  const rows: string[][] = [];
  steps.forEach((s) => {
    const l = layer.get(s.id) ?? 0;
    (rows[l] ??= []).push(s.id);
  });
  const widest = Math.max(1, ...rows.map((r) => r?.length ?? 0));
  const inner = widest * W + (widest - 1) * GAP_X;
  const pos = new Map<string, { x: number; y: number }>();
  rows.forEach((r, l) => {
    const width = r.length * W + (r.length - 1) * GAP_X;
    r.forEach((id, i) => pos.set(id, { x: PAD + (inner - width) / 2 + i * (W + GAP_X), y: TOP + l * (H + GAP_Y) }));
  });
  const backCount = edges.filter((e) => e.back).length;
  return {
    edges,
    pos,
    reachable,
    width: PAD * 2 + inner + (backCount ? 60 + backCount * 18 : 0),
    height: TOP + rows.length * (H + GAP_Y) + 10,
    right: PAD + inner,
  };
};

const engineName = (spec: WorkflowSpec, name?: string) => (name ? spec.engines?.[name]?.displayName || name : '');

/** Who does the step, in words: the engine that runs it, else the one it watches. */
const doneBy = (spec: WorkflowSpec, s: FlowStep) => {
  if (s.run) return `${engineName(spec, s.run.engine)} · ${Object.values(s.run.ref ?? {}).join(' ')}`;
  if (s.observe) return `${engineName(spec, s.observe.engine)} · ${s.observe.object}`;
  if (s.gate) return engineName(spec, s.gate.engine);
  return '';
};

export const FlowGraph: FC<{ spec: WorkflowSpec; selected?: string; onSelect: (id: string) => void }> = ({
  spec,
  selected,
  onSelect,
}) => {
  const steps = spec.steps ?? [];
  if (steps.length === 0) return null;
  const start = spec.start || steps[0].id;
  const g = layout(steps, start);
  const startPos = g.pos.get(start);
  let backIndex = 0;

  return (
    <svg width={g.width} height={g.height} role="img" aria-label="Workflow steps" style={{ display: 'block' }}>
      <defs>
        <marker id="ee-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
          <path d="M0,0 L10,5 L0,10 z" fill="var(--pf-t--global--border--color--hover)" />
        </marker>
      </defs>

      {startPos && (
        <g>
          <circle cx={startPos.x + W / 2} cy={TOP - 30} r={7} fill="var(--pf-t--global--icon--color--regular)" />
          <line
            x1={startPos.x + W / 2}
            y1={TOP - 23}
            x2={startPos.x + W / 2}
            y2={startPos.y}
            stroke="var(--pf-t--global--border--color--hover)"
            markerEnd="url(#ee-arrow)"
          />
        </g>
      )}

      {g.edges.map((e) => {
        const a = g.pos.get(e.from);
        const b = g.pos.get(e.to);
        if (!a || !b) return null;
        let d: string;
        let lx: number;
        let ly: number;
        if (e.back) {
          const x = g.right + 30 + backIndex++ * 18;
          const y1 = a.y + H / 2;
          const y2 = b.y + H / 2;
          d = `M${a.x + W},${y1} C${x},${y1} ${x},${y2} ${b.x + W},${y2}`;
          lx = x - 4;
          ly = (y1 + y2) / 2;
        } else {
          const x1 = a.x + W / 2;
          const y1 = a.y + H;
          const x2 = b.x + W / 2;
          const y2 = b.y;
          const dy = (y2 - y1) / 2;
          d = `M${x1},${y1} C${x1},${y1 + dy} ${x2},${y2 - dy} ${x2},${y2}`;
          lx = (x1 + x2) / 2 + 6;
          ly = (y1 + y2) / 2 + 4;
        }
        return (
          <g key={`${e.from}>${e.to}`}>
            <path
              d={d}
              fill="none"
              stroke="var(--pf-t--global--border--color--hover)"
              strokeDasharray={e.back ? '5 4' : undefined}
              markerEnd="url(#ee-arrow)"
            />
            {e.label && (
              <text
                x={lx}
                y={ly}
                textAnchor={e.back ? 'end' : 'start'}
                fontSize={11}
                fill="var(--pf-t--global--text--color--subtle)"
              >
                <title>{e.label}</title>
                {short(e.label, e.back ? 22 : 34)}
              </text>
            )}
          </g>
        );
      })}

      {steps.map((s) => {
        const p = g.pos.get(s.id);
        if (!p) return null;
        const isSel = s.id === selected;
        const unreached = !g.reachable.has(s.id);
        const ends = !(s.next ?? []).length;
        const tags = [s.gate && `${s.gate.kind}${s.gate.when ? ' (if)' : ''}`, s.forEach && 'repeats'].filter(Boolean);
        return (
          <g key={s.id} onClick={() => onSelect(s.id)} style={{ cursor: 'pointer' }}>
            <title>{s.description || s.name}</title>
            <rect
              x={p.x}
              y={p.y}
              width={W}
              height={H}
              rx={8}
              fill="var(--pf-t--global--background--color--primary--default)"
              stroke={
                isSel
                  ? 'var(--pf-t--global--border--color--clicked)'
                  : unreached
                    ? 'var(--pf-t--global--border--color--status--warning--default)'
                    : 'var(--pf-t--global--border--color--default)'
              }
              strokeWidth={isSel ? 2.5 : 1.2}
              strokeDasharray={s.gate ? '6 3' : undefined}
            />
            <text x={p.x + 12} y={p.y + 22} fontSize={14} fontWeight={600} fill="var(--pf-t--global--text--color--regular)">
              {short(s.name, 24)}
            </text>
            {s.phase && (
              <text x={p.x + W - 10} y={p.y + 20} fontSize={10} textAnchor="end" fill="var(--pf-t--global--text--color--subtle)">
                {s.phase}
              </text>
            )}
            <text x={p.x + 12} y={p.y + 40} fontSize={11} fill="var(--pf-t--global--text--color--subtle)">
              {short(doneBy(spec, s), 32)}
            </text>
            {tags.length > 0 && (
              <text x={p.x + 12} y={p.y + 56} fontSize={11} fill="var(--pf-t--global--text--color--regular)">
                {tags.join(' · ')}
              </text>
            )}
            {ends && (
              <g>
                <line
                  x1={p.x + W / 2}
                  y1={p.y + H}
                  x2={p.x + W / 2}
                  y2={p.y + H + 18}
                  stroke="var(--pf-t--global--border--color--hover)"
                />
                <circle
                  cx={p.x + W / 2}
                  cy={p.y + H + 24}
                  r={6}
                  fill="none"
                  strokeWidth={3}
                  stroke="var(--pf-t--global--icon--color--regular)"
                />
              </g>
            )}
          </g>
        );
      })}
    </svg>
  );
};
