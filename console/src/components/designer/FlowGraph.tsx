import { useRef, useState } from 'react';
import type { DragEvent, FC, MouseEvent } from 'react';

import type { FlowStep, WorkflowSpec } from './api';

// Left-to-right layout: each step sits in the column of its longest path from the start;
// transitions back to an earlier step (fix, changes requested) loop round underneath.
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

type Edge = { from: string; index: number; to: string; label: string; when?: string; back: boolean };

const short = (s: string, n: number) => (s.length > n ? `${s.slice(0, n - 1)}…` : s);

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
    (s.next ?? []).forEach((n, index) => {
      if (byId.has(n.to)) {
        edges.push({ from: s.id, index, to: n.to, label: n.label ?? '', when: n.when, back: back.has(`${s.id}>${n.to}`) });
      }
    }),
  );

  // longest path over forward edges (a DAG once back edges are out)
  const col = new Map<string, number>();
  const reachable = new Set<string>();
  const mark = (id: string) => {
    if (reachable.has(id)) return;
    reachable.add(id);
    edges.filter((e) => e.from === id && !e.back).forEach((e) => mark(e.to));
  };
  if (byId.has(start)) mark(start);
  steps.forEach((s) => reachable.has(s.id) && col.set(s.id, 0));
  let changed = true;
  while (changed) {
    changed = false;
    for (const e of edges) {
      if (e.back || !reachable.has(e.from)) continue;
      const c = (col.get(e.from) ?? 0) + 1;
      if (c > (col.get(e.to) ?? -1) && c <= steps.length) {
        col.set(e.to, c);
        changed = true;
      }
    }
  }
  const last = Math.max(-1, ...Array.from(col.values()));
  steps.forEach((s) => !col.has(s.id) && col.set(s.id, last + 1)); // unreached

  const cols: string[][] = [];
  steps.forEach((s) => {
    const c = col.get(s.id) ?? 0;
    (cols[c] ??= []).push(s.id);
  });
  const tallest = Math.max(1, ...cols.map((c) => c?.length ?? 0));
  const inner = tallest * H + (tallest - 1) * GAP_Y;
  const pos = new Map<string, { x: number; y: number }>();
  cols.forEach((c, i) => {
    const height = c.length * H + (c.length - 1) * GAP_Y;
    c.forEach((id, j) =>
      pos.set(id, { x: LEFT + i * (W + GAP_X), y: PAD + LABEL + (inner - height) / 2 + j * (H + GAP_Y) }),
    );
  });
  const backCount = edges.filter((e) => e.back).length;
  const bottom = PAD + LABEL + inner;
  return {
    edges,
    pos,
    col,
    reachable,
    bottom,
    width: LEFT + cols.length * (W + GAP_X),
    height: bottom + (backCount ? 34 + backCount * 22 : 0) + PAD,
  };
};

type PhaseBox = { phase: string; x: number; y: number; w: number; h: number };

/** One box per phase and run of consecutive columns, around that phase's steps. */
const phaseBoxes = (steps: FlowStep[], pos: Map<string, { x: number; y: number }>, col: Map<string, number>) => {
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

const engineName = (spec: WorkflowSpec, name?: string) => (name ? spec.engines?.[name]?.displayName || name : '');

/** Who does the step, in words: the engine that runs it, else the one it watches. */
const doneBy = (spec: WorkflowSpec, s: FlowStep) => {
  if (s.run) return `${engineName(spec, s.run.engine)} · ${Object.values(s.run.ref ?? {}).join(' ')}`;
  if (s.observe) return `${engineName(spec, s.observe.engine)} · ${s.observe.object}`;
  if (s.gate) return engineName(spec, s.gate.engine);
  return '';
};

const LINE = 'var(--pf-t--global--border--color--hover)';
const SUBTLE = 'var(--pf-t--global--text--color--subtle)';

export type EdgeRef = { from: string; index: number };

type Props = {
  spec: WorkflowSpec;
  selected?: string;
  onSelect: (id: string) => void;
  /** Edit mode: transitions are selectable, steps get a handle to connect them, offers drop in. */
  editing?: boolean;
  selectedEdge?: EdgeRef;
  onSelectEdge?: (e: EdgeRef) => void;
  onConnect?: (from: string, to: string) => void;
  /** A palette offer dropped on the canvas: after the step it was dropped on, if any. */
  onDropOffer?: (key: string, after?: string) => void;
};

export const FlowGraph: FC<Props> = ({
  spec,
  selected,
  onSelect,
  editing,
  selectedEdge,
  onSelectEdge,
  onConnect,
  onDropOffer,
}) => {
  const svg = useRef<SVGSVGElement>(null);
  const [drag, setDrag] = useState<{ from: string; x: number; y: number }>();
  const steps = spec.steps ?? [];
  const start = spec.start || steps[0]?.id;
  const g = layout(steps, start ?? '');
  const startPos = start ? g.pos.get(start) : undefined;
  let backIndex = 0;

  // pointer position in the drawing's coordinates
  const at = (e: { clientX: number; clientY: number }) => {
    const m = svg.current?.getScreenCTM();
    if (!m) return { x: 0, y: 0 };
    const p = new DOMPoint(e.clientX, e.clientY).matrixTransform(m.inverse());
    return { x: p.x, y: p.y };
  };
  const stepAt = (p: { x: number; y: number }) =>
    steps.find((s) => {
      const q = g.pos.get(s.id);
      return q && p.x >= q.x && p.x <= q.x + W && p.y >= q.y && p.y <= q.y + H;
    })?.id;

  const width = Math.max(g.width, editing ? 640 : 0);
  const height = Math.max(g.height, editing ? 220 : 0);

  return (
    <svg
      ref={svg}
      width={width}
      height={height}
      role="img"
      aria-label="Workflow steps"
      style={{ display: 'block' }}
      onMouseMove={(e: MouseEvent) => drag && setDrag({ ...drag, ...at(e) })}
      onMouseUp={(e: MouseEvent) => {
        if (!drag) return;
        const to = stepAt(at(e));
        if (to && to !== drag.from) onConnect?.(drag.from, to);
        setDrag(undefined);
      }}
      onMouseLeave={() => setDrag(undefined)}
      onDragOver={(e: DragEvent) => editing && e.preventDefault()}
      onDrop={(e: DragEvent) => {
        const key = e.dataTransfer.getData('text/x-eagleeye-offer');
        if (!editing || !key) return;
        e.preventDefault();
        onDropOffer?.(key, stepAt(at(e)));
      }}
    >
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

      {startPos && (
        <g>
          <circle cx={LEFT - 36} cy={startPos.y + H / 2} r={7} fill="var(--pf-t--global--icon--color--regular)" />
          <line x1={LEFT - 29} y1={startPos.y + H / 2} x2={startPos.x} y2={startPos.y + H / 2} stroke={LINE} markerEnd="url(#ee-arrow)" />
        </g>
      )}

      {g.edges.map((e) => {
        const a = g.pos.get(e.from);
        const b = g.pos.get(e.to);
        if (!a || !b) return null;
        let d: string;
        let lx: number;
        let ly: number;
        let text = e.label;
        if (e.back) {
          const y = g.bottom + 30 + backIndex++ * 22;
          const x1 = a.x + W / 2;
          const x2 = b.x + W / 2 + 14;
          d = `M${x1},${a.y + H} C${x1},${y} ${x2},${y} ${x2},${b.y + H}`;
          lx = (x1 + x2) / 2;
          ly = y - 4;
          text = text || short(e.when ?? '', 40);
        } else {
          const x1 = a.x + W;
          const y1 = a.y + H / 2;
          const x2 = b.x;
          const y2 = b.y + H / 2;
          const dx = (x2 - x1) / 2;
          d = `M${x1},${y1} C${x1 + dx},${y1} ${x2 - dx},${y2} ${x2},${y2}`;
          lx = (x1 + x2) / 2;
          ly = (y1 + y2) / 2 - 6;
          text = short(text || (e.when ? 'if' : ''), 14);
        }
        const isSel = selectedEdge?.from === e.from && selectedEdge.index === e.index;
        return (
          <g
            key={`${e.from}>${e.to}`}
            onClick={editing ? () => onSelectEdge?.({ from: e.from, index: e.index }) : undefined}
            style={editing ? { cursor: 'pointer' } : undefined}
          >
            <title>{[e.label, e.when].filter(Boolean).join(': ') || 'next'}</title>
            {editing && <path d={d} fill="none" stroke="transparent" strokeWidth={12} />}
            <path
              d={d}
              fill="none"
              stroke={isSel ? 'var(--pf-t--global--border--color--clicked)' : LINE}
              strokeWidth={isSel ? 2.5 : 1}
              strokeDasharray={e.back ? '5 4' : undefined}
              markerEnd="url(#ee-arrow)"
            />
            {text && (
              <text x={lx} y={ly} textAnchor="middle" fontSize={11} fill={SUBTLE}>
                {text}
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
            <text x={p.x + 12} y={p.y + 41} fontSize={11} fill={SUBTLE}>
              {short(doneBy(spec, s), 28)}
            </text>
            {tags.length > 0 && (
              <text x={p.x + 12} y={p.y + 59} fontSize={11} fill="var(--pf-t--global--text--color--regular)">
                {tags.join(' · ')}
              </text>
            )}
            {ends && !editing && (
              <g>
                <line x1={p.x + W} y1={p.y + H / 2} x2={p.x + W + 22} y2={p.y + H / 2} stroke={LINE} />
                <circle
                  cx={p.x + W + 30}
                  cy={p.y + H / 2}
                  r={6}
                  fill="none"
                  strokeWidth={3}
                  stroke="var(--pf-t--global--icon--color--regular)"
                />
              </g>
            )}
            {editing && (
              <circle
                cx={p.x + W}
                cy={p.y + H / 2}
                r={7}
                fill="var(--pf-t--global--background--color--primary--default)"
                stroke="var(--pf-t--global--border--color--clicked)"
                strokeWidth={2}
                style={{ cursor: 'crosshair' }}
                onMouseDown={(e: MouseEvent) => {
                  e.stopPropagation();
                  e.preventDefault();
                  setDrag({ from: s.id, ...at(e) });
                }}
                onClick={(e: MouseEvent) => e.stopPropagation()}
              >
                <title>Drag to the next step</title>
              </circle>
            )}
          </g>
        );
      })}

      {drag &&
        (() => {
          const p = g.pos.get(drag.from);
          return p ? (
            <line
              x1={p.x + W}
              y1={p.y + H / 2}
              x2={drag.x}
              y2={drag.y}
              stroke="var(--pf-t--global--border--color--clicked)"
              strokeWidth={2}
              strokeDasharray="4 3"
              markerEnd="url(#ee-arrow)"
              pointerEvents="none"
            />
          ) : null;
        })()}
    </svg>
  );
};
