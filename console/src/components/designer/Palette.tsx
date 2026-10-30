import { ExpandableSection, Menu, MenuContent, MenuGroup, MenuItem, MenuList, SearchInput } from '@patternfly/react-core';
import { useState } from 'react';
import type { DragEvent, FC } from 'react';

import type { EngineType, FlowStep, WorkflowSpec } from './api';
import { freeId } from './edit';

/** A step the palette offers: the step and the engines it needs. */
export type Offer = { key: string; label: string; detail: string; group: string; step: FlowStep; engines: WorkflowSpec['engines'] };

// Default engine names when a workflow has none of a type yet.
const defaultName: Record<string, string> = { ao: 'aap', 'gitlab-ci': 'gitlab' };
// The ref key a "run" binding starts with, per type (the others stay available in the form).
const runKey: Record<string, string> = { tekton: 'pipeline', ao: 'jobTemplate', 'gitlab-ci': 'job', argocd: 'application' };

const words = (s: string) => s.replace(/([a-z])([A-Z])/g, '$1 $2').toLowerCase();
const title = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/** The engine of type t in spec (an existing one, else a new one to declare). */
const engineFor = (spec: WorkflowSpec | undefined, t: EngineType) => {
  const found = Object.entries(spec?.engines ?? {}).find(([, e]) => e.type === t.name);
  if (found) return { name: found[0], engines: {} };
  const name = defaultName[t.name] ?? t.name;
  return { name, engines: { [name]: { type: t.name, displayName: t.title } } };
};

/** What each tool's adapter can do: run, watch one of its objects, hold a gate. */
export const toolOffers = (types: EngineType[], spec: WorkflowSpec | undefined): Offer[] =>
  types.flatMap((t) => {
    const { name, engines } = engineFor(spec, t);
    const out: Offer[] = [];
    if (t.canStart && t.refKeys.length) {
      const k = runKey[t.name] ?? t.refKeys[0];
      out.push({
        key: `${t.name}/run`,
        group: t.title,
        label: `Run ${words(k)}`,
        detail: `${t.title} runs it`,
        engines,
        step: { id: freeId(spec, `run-${k}`), name: title(words(k)), run: { engine: name, ref: { [k]: '' } } },
      });
    }
    for (const o of t.objects) {
      out.push({
        key: `${t.name}/${o}`,
        group: t.title,
        label: title(words(o)),
        detail: `watch a ${words(o)}`,
        engines,
        step: { id: freeId(spec, o), name: title(words(o)), observe: { engine: name, object: o, match: '' } },
      });
    }
    if (t.hasGates) {
      out.push({
        key: `${t.name}/approval`,
        group: t.title,
        label: 'Approval',
        detail: `${t.title} holds it`,
        engines,
        step: { id: freeId(spec, 'approval'), name: 'Approval', gate: { kind: 'approval', engine: name, ref: {} } },
      });
    }
    return out;
  });

/** The steps of the templates, to reuse (with the engines they use, transitions left out). */
export const templateOffers = (
  templates: { name: string; spec: WorkflowSpec }[],
  spec: WorkflowSpec | undefined,
): Offer[] =>
  templates.flatMap(({ name, spec: t }) =>
    (t.steps ?? []).map((s) => {
      const used = [s.run?.engine, s.observe?.engine, s.gate?.engine].filter((e): e is string => !!e);
      const engines: WorkflowSpec['engines'] = {};
      used.forEach((e) => {
        if (t.engines?.[e] && !spec?.engines?.[e]) engines[e] = t.engines[e];
      });
      const { next: _next, ...rest } = s;
      return {
        key: `${name}/${s.id}`,
        group: t.title || name,
        label: s.name,
        detail: [s.run && 'runs', s.observe && `watches ${words(s.observe.object)}`, s.gate && s.gate.kind]
          .filter(Boolean)
          .join(', '),
        engines,
        step: { ...rest, id: freeId(spec, s.id) },
      };
    }),
  );

const OfferList: FC<{ offers: Offer[]; onAdd: (o: Offer) => void }> = ({ offers, onAdd }) => {
  const groups = Array.from(new Set(offers.map((o) => o.group)));
  return (
    <Menu isPlain isScrollable onSelect={(_e, key) => onAdd(offers.find((o) => o.key === key)!)}>
      <MenuContent>
        {groups.map((g) => (
          <MenuGroup key={g} label={g}>
            <MenuList>
              {offers
                .filter((o) => o.group === g)
                .map((o) => (
                  <MenuItem
                    key={o.key}
                    itemId={o.key}
                    description={o.detail}
                    draggable
                    onDragStart={(e: DragEvent) => e.dataTransfer.setData('text/x-eagleeye-offer', o.key)}
                  >
                    {o.label}
                  </MenuItem>
                ))}
            </MenuList>
          </MenuGroup>
        ))}
      </MenuContent>
    </Menu>
  );
};

/** The steps that can be added: from the tools, and from the templates. */
export const Palette: FC<{ tools: Offer[]; templates: Offer[]; onAdd: (o: Offer) => void }> = ({
  tools,
  templates,
  onAdd,
}) => {
  const [q, setQ] = useState('');
  const [openTools, setOpenTools] = useState(true);
  const [openTemplates, setOpenTemplates] = useState(false);
  const match = (o: Offer) => !q || `${o.group} ${o.label} ${o.detail}`.toLowerCase().includes(q.toLowerCase());
  return (
    <div style={{ width: 270, flexShrink: 0, overflowY: 'auto', maxHeight: '100%', paddingRight: 8 }}>
      <SearchInput value={q} onChange={(_e, v) => setQ(v)} onClear={() => setQ('')} aria-label="Find a step" />
      <ExpandableSection toggleText="Tools" isExpanded={openTools} onToggle={(_e, v) => setOpenTools(v)}>
        <OfferList offers={tools.filter(match)} onAdd={onAdd} />
      </ExpandableSection>
      {templates.length > 0 && (
        <ExpandableSection
          toggleText="From templates"
          isExpanded={openTemplates}
          onToggle={(_e, v) => setOpenTemplates(v)}
        >
          <OfferList offers={templates.filter(match)} onAdd={onAdd} />
        </ExpandableSection>
      )}
    </div>
  );
};
