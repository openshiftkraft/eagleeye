import {
  Button,
  Checkbox,
  Flex,
  FlexItem,
  Form,
  FormGroup,
  FormSection,
  FormSelect,
  FormSelectOption,
  TextInput,
} from '@patternfly/react-core';
import { MinusCircleIcon, PlusCircleIcon } from '@patternfly/react-icons';
import { useEffect, useState } from 'react';
import type { FC } from 'react';

import type { EngineType, FlowStep, WorkflowSpec } from './api';
import { removeStep, renameStep, setSpecField, setStepField } from './edit';
import type { EdgeRef } from './FlowGraph';

type EditProps = { yaml: string; spec: WorkflowSpec; types: EngineType[]; onYaml: (y: string) => void };

const mono = { fontFamily: 'var(--pf-t--global--font--family--mono)' };
const GATE_KINDS = ['approval', 'check', 'health', 'policy', 'window'];
const ROLES = ['ticket', 'commit', 'change', 'check', 'review', 'merge', 'build', 'sbom', 'deployment', 'release'];

/** A text field that writes when it changes; expressions are shown in a code font. */
const Field: FC<{
  label: string;
  value?: string;
  onChange: (v: string) => void;
  expr?: boolean;
  list?: string;
  placeholder?: string;
}> = ({ label, value, onChange, expr, list, placeholder }) => (
  <FormGroup label={label} fieldId={label}>
    <TextInput
      id={label}
      value={value ?? ''}
      onChange={(_e, v) => onChange(v)}
      style={expr ? mono : undefined}
      list={list}
      placeholder={placeholder}
    />
  </FormGroup>
);

/** A text field that writes when left (renames would otherwise happen on every key). */
const LazyField: FC<{ label: string; value: string; onCommit: (v: string) => void }> = ({ label, value, onCommit }) => {
  const [v, setV] = useState(value);
  useEffect(() => setV(value), [value]);
  return (
    <FormGroup label={label} fieldId={label}>
      <TextInput
        id={label}
        value={v}
        onChange={(_e, x) => setV(x)}
        onBlur={() => v !== value && onCommit(v)}
        onKeyDown={(e) => e.key === 'Enter' && v !== value && onCommit(v)}
      />
    </FormGroup>
  );
};

const EngineSelect: FC<{
  label: string;
  value?: string;
  spec: WorkflowSpec;
  types: EngineType[];
  only?: (t: EngineType) => boolean;
  onChange: (v: string) => void;
}> = ({ label, value, spec, types, only, onChange }) => (
  <FormGroup label={label} fieldId={label}>
    <FormSelect id={label} value={value ?? ''} onChange={(_e, v) => onChange(v)}>
      <FormSelectOption value="" label="None" />
      {Object.entries(spec.engines ?? {})
        .filter(([, e]) => {
          const t = types.find((x) => x.name === e.type);
          return !only || (t && only(t));
        })
        .map(([n, e]) => (
          <FormSelectOption key={n} value={n} label={e.displayName || n} />
        ))}
    </FormSelect>
  </FormGroup>
);

const typeOf = (spec: WorkflowSpec, types: EngineType[], engine?: string) =>
  types.find((t) => t.name === spec.engines?.[engine ?? '']?.type);

/** The ref keys of a binding, per what its engine type takes. */
const RefFields: FC<{ keys: string[]; values?: Record<string, string>; onChange: (k: string, v: string) => void }> = ({
  keys,
  values,
  onChange,
}) => (
  <>
    {keys.map((k) => (
      <Field key={k} label={k} value={values?.[k]} onChange={(v) => onChange(k, v)} />
    ))}
  </>
);

export const StepForm: FC<EditProps & { step: FlowStep; onSelect: (id?: string) => void }> = ({
  yaml,
  spec,
  types,
  onYaml,
  step,
  onSelect,
}) => {
  const set = (path: (string | number)[], v: unknown) => onYaml(setStepField(yaml, step.id, path, v));
  const run = typeOf(spec, types, step.run?.engine);
  const obs = typeOf(spec, types, step.observe?.engine);
  const gate = typeOf(spec, types, step.gate?.engine);
  const phases = Array.from(new Set((spec.steps ?? []).map((s) => s.phase).filter(Boolean))) as string[];
  const others = (spec.steps ?? []).filter((s) => s.id !== step.id);

  return (
    <Form isHorizontal onSubmit={(e) => e.preventDefault()}>
      <Flex>
        <FlexItem>
          <Button variant="secondary" size="sm" onClick={() => onYaml(setSpecField(yaml, ['start'], step.id))}>
            Start here
          </Button>
        </FlexItem>
        <FlexItem>
          <Button
            variant="danger"
            size="sm"
            onClick={() => {
              onYaml(removeStep(yaml, step.id));
              onSelect(undefined);
            }}
          >
            Delete step
          </Button>
        </FlexItem>
      </Flex>

      <FormSection title="Step">
        <Field label="Name" value={step.name} onChange={(v) => set(['name'], v)} />
        <LazyField
          label="Id"
          value={step.id}
          onCommit={(v) => {
            onYaml(renameStep(yaml, step.id, v));
            onSelect(v);
          }}
        />
        <Field label="Phase" value={step.phase} onChange={(v) => set(['phase'], v)} list="ee-phases" />
        <datalist id="ee-phases">
          {phases.map((p) => (
            <option key={p} value={p} />
          ))}
        </datalist>
        <Field label="Description" value={step.description} onChange={(v) => set(['description'], v)} />
      </FormSection>

      <FormSection title="Runs">
        <EngineSelect
          label="Tool"
          value={step.run?.engine}
          spec={spec}
          types={types}
          only={(t) => t.canStart}
          onChange={(v) => set(['run'], v ? { engine: v, ref: {} } : undefined)}
        />
        {run && (
          <RefFields keys={run.refKeys} values={step.run?.ref} onChange={(k, v) => set(['run', 'ref', k], v)} />
        )}
      </FormSection>

      <FormSection title="Watches">
        <EngineSelect
          label="Tool"
          value={step.observe?.engine}
          spec={spec}
          types={types}
          only={(t) => t.objects.length > 0}
          onChange={(v) => {
            const t = types.find((x) => x.name === spec.engines?.[v]?.type);
            set(['observe'], v ? { engine: v, object: t?.objects[0] ?? '', match: step.observe?.match ?? '' } : undefined);
          }}
        />
        {obs && (
          <>
            <FormGroup label="Object" fieldId="ee-object">
              <FormSelect id="ee-object" value={step.observe?.object ?? ''} onChange={(_e, v) => set(['observe', 'object'], v)}>
                {obs.objects.map((o) => (
                  <FormSelectOption key={o} value={o} label={o} />
                ))}
              </FormSelect>
            </FormGroup>
            <Field label="Match" value={step.observe?.match} onChange={(v) => set(['observe', 'match'], v)} expr />
          </>
        )}
      </FormSection>

      <FormSection title="Gate">
        <FormGroup label="Kind" fieldId="ee-gate-kind">
          <FormSelect
            id="ee-gate-kind"
            value={step.gate?.kind ?? ''}
            onChange={(_e, v) => {
              if (!v) return set(['gate'], undefined);
              if (step.gate) return set(['gate', 'kind'], v);
              const holder = Object.entries(spec.engines ?? {}).find(
                ([, e]) => types.find((t) => t.name === e.type)?.hasGates,
              )?.[0];
              set(['gate'], { kind: v, engine: holder ?? '', ref: {} });
            }}
          >
            <FormSelectOption value="" label="None" />
            {GATE_KINDS.map((k) => (
              <FormSelectOption key={k} value={k} label={k} />
            ))}
          </FormSelect>
        </FormGroup>
        {step.gate && (
          <>
            <EngineSelect
              label="Held by"
              value={step.gate.engine}
              spec={spec}
              types={types}
              only={(t) => t.hasGates}
              onChange={(v) => set(['gate', 'engine'], v)}
            />
            {gate && (
              <RefFields keys={gate.refKeys} values={step.gate.ref} onChange={(k, v) => set(['gate', 'ref', k], v)} />
            )}
            <Field label="Applies when" value={step.gate.when} onChange={(v) => set(['gate', 'when'], v)} expr />
          </>
        )}
      </FormSection>

      <FormSection title="Repeats">
        <Field label="For each" value={step.forEach} onChange={(v) => set(['forEach'], v)} expr placeholder="environments" />
      </FormSection>

      <FormSection title="State">
        {(['running', 'waiting', 'done', 'failed', 'skipped'] as const).map((k) => (
          <Field key={k} label={k} value={step.state?.[k]} onChange={(v) => set(['state', k], v)} expr />
        ))}
      </FormSection>

      <FormSection title="Record">
        <Field label="Role" value={step.record?.role} onChange={(v) => set(['record', 'role'], v)} list="ee-roles" />
        <datalist id="ee-roles">
          {ROLES.map((r) => (
            <option key={r} value={r} />
          ))}
        </datalist>
        {(['title', 'url', 'actor'] as const).map((k) => (
          <Field key={k} label={k} value={step.record?.[k]} onChange={(v) => set(['record', k], v)} expr />
        ))}
      </FormSection>

      <FormSection title="Next">
        {(step.next ?? []).map((n, i) => (
          <Flex key={`${n.to}-${i}`} alignItems={{ default: 'alignItemsCenter' }} flexWrap={{ default: 'nowrap' }}>
            <FlexItem>
              <FormSelect
                aria-label="To"
                value={n.to}
                onChange={(_e, v) => set(['next', i, 'to'], v)}
                style={{ width: 160 }}
              >
                {others.map((s) => (
                  <FormSelectOption key={s.id} value={s.id} label={s.name} />
                ))}
              </FormSelect>
            </FlexItem>
            <FlexItem grow={{ default: 'grow' }}>
              <TextInput
                aria-label="When"
                placeholder="when (empty: otherwise)"
                value={n.when ?? ''}
                onChange={(_e, v) => set(['next', i, 'when'], v)}
                style={mono}
              />
            </FlexItem>
            <FlexItem>
              <Button
                variant="plain"
                aria-label="Remove"
                icon={<MinusCircleIcon />}
                onClick={() =>
                  set(
                    ['next'],
                    (step.next ?? []).filter((_x, j) => j !== i),
                  )
                }
              />
            </FlexItem>
          </Flex>
        ))}
        {others.length > 0 && (
          <Button
            variant="link"
            icon={<PlusCircleIcon />}
            onClick={() => set(['next', (step.next ?? []).length], { to: others[0].id, ...(step.next?.length ? { when: 'true' } : {}) })}
          >
            Add transition
          </Button>
        )}
      </FormSection>
    </Form>
  );
};

export const TransitionForm: FC<EditProps & { edge: EdgeRef; onDone: () => void }> = ({ yaml, spec, onYaml, edge, onDone }) => {
  const from = spec.steps?.find((s) => s.id === edge.from);
  const t = from?.next?.[edge.index];
  if (!from || !t) return null;
  const set = (k: string, v: unknown) => onYaml(setStepField(yaml, from.id, ['next', edge.index, k], v));
  return (
    <Form isHorizontal onSubmit={(e) => e.preventDefault()}>
      <FormSection title={`From ${from.name}`}>
        <FormGroup label="To" fieldId="ee-to">
          <FormSelect id="ee-to" value={t.to} onChange={(_e, v) => set('to', v)}>
            {(spec.steps ?? [])
              .filter((s) => s.id !== from.id)
              .map((s) => (
                <FormSelectOption key={s.id} value={s.id} label={s.name} />
              ))}
          </FormSelect>
        </FormGroup>
        <Field label="When" value={t.when} onChange={(v) => set('when', v)} expr placeholder="empty: otherwise" />
        <Field label="Label" value={t.label} onChange={(v) => set('label', v)} />
      </FormSection>
      <Flex>
        <Button
          variant="danger"
          size="sm"
          onClick={() => {
            onYaml(
              setStepField(
                yaml,
                from.id,
                ['next'],
                (from.next ?? []).filter((_x, j) => j !== edge.index),
              ),
            );
            onDone();
          }}
        >
          Delete transition
        </Button>
      </Flex>
    </Form>
  );
};

export const WorkflowForm: FC<EditProps> = ({ yaml, spec, types, onYaml }) => {
  const set = (path: (string | number)[], v: unknown) => onYaml(setSpecField(yaml, path, v));
  const [newType, setNewType] = useState('');
  const engines = Object.entries(spec.engines ?? {});
  return (
    <Form isHorizontal onSubmit={(e) => e.preventDefault()}>
      <FormSection title="Workflow">
        <Field label="Title" value={spec.title} onChange={(v) => set(['title'], v)} />
        <Field label="Description" value={spec.description} onChange={(v) => set(['description'], v)} />
        <FormGroup label="Start" fieldId="ee-start">
          <FormSelect id="ee-start" value={spec.start ?? ''} onChange={(_e, v) => set(['start'], v)}>
            <FormSelectOption value="" label="First step" />
            {(spec.steps ?? []).map((s) => (
              <FormSelectOption key={s.id} value={s.id} label={s.name} />
            ))}
          </FormSelect>
        </FormGroup>
      </FormSection>

      <FormSection title="Tools">
        {engines.map(([n, e]) => (
          <Flex key={n} alignItems={{ default: 'alignItemsCenter' }} flexWrap={{ default: 'nowrap' }}>
            <FlexItem style={{ width: 110 }}>
              <code>{n}</code>
            </FlexItem>
            <FlexItem style={{ width: 120 }}>{types.find((t) => t.name === e.type)?.title ?? e.type}</FlexItem>
            <FlexItem grow={{ default: 'grow' }}>
              <TextInput
                aria-label="Display name"
                value={e.displayName ?? ''}
                onChange={(_e, v) => set(['engines', n, 'displayName'], v)}
              />
            </FlexItem>
            <FlexItem>
              <Button variant="plain" aria-label="Remove" icon={<MinusCircleIcon />} onClick={() => set(['engines', n], undefined)} />
            </FlexItem>
          </Flex>
        ))}
        <Flex alignItems={{ default: 'alignItemsCenter' }}>
          <FlexItem>
            <FormSelect aria-label="Tool type" value={newType} onChange={(_e, v) => setNewType(v)} style={{ width: 240 }}>
              <FormSelectOption value="" label="Add a tool…" />
              {types.map((t) => (
                <FormSelectOption key={t.name} value={t.name} label={t.title} />
              ))}
            </FormSelect>
          </FlexItem>
          <FlexItem>
            <Button
              variant="link"
              icon={<PlusCircleIcon />}
              isDisabled={!newType}
              onClick={() => {
                const t = types.find((x) => x.name === newType)!;
                let name = t.name === 'ao' ? 'aap' : t.name === 'gitlab-ci' ? 'gitlab' : t.name;
                for (let i = 2; spec.engines?.[name]; i++) name = `${t.name}-${i}`;
                set(['engines', name], { type: t.name, displayName: t.title });
                setNewType('');
              }}
            >
              Add
            </Button>
          </FlexItem>
        </Flex>
      </FormSection>

      <FormSection title="Inputs">
        {(spec.inputs ?? []).map((inp, i) => (
          <Flex key={i} alignItems={{ default: 'alignItemsCenter' }} flexWrap={{ default: 'nowrap' }}>
            <FlexItem>
              <TextInput aria-label="Name" value={inp.name} onChange={(_e, v) => set(['inputs', i, 'name'], v)} />
            </FlexItem>
            <FlexItem grow={{ default: 'grow' }}>
              <TextInput aria-label="Title" placeholder="title" value={inp.title ?? ''} onChange={(_e, v) => set(['inputs', i, 'title'], v)} />
            </FlexItem>
            <FlexItem>
              <Checkbox id={`ee-req-${i}`} label="required" isChecked={!!inp.required} onChange={(_e, v) => set(['inputs', i, 'required'], v || undefined)} />
            </FlexItem>
            <FlexItem>
              <Button
                variant="plain"
                aria-label="Remove"
                icon={<MinusCircleIcon />}
                onClick={() => set(['inputs'], (spec.inputs ?? []).filter((_x, j) => j !== i))}
              />
            </FlexItem>
          </Flex>
        ))}
        <Button variant="link" icon={<PlusCircleIcon />} onClick={() => set(['inputs', (spec.inputs ?? []).length], { name: 'input' })}>
          Add input
        </Button>
      </FormSection>

      <FormSection title="Environments">
        {(spec.environments ?? []).map((env, i) => (
          <Flex key={i} alignItems={{ default: 'alignItemsCenter' }} flexWrap={{ default: 'nowrap' }}>
            <FlexItem>
              <TextInput aria-label="Name" value={env.name} onChange={(_e, v) => set(['environments', i, 'name'], v)} style={{ width: 110 }} />
            </FlexItem>
            <FlexItem>
              <FormSelect
                aria-label="Deployed by"
                value={env.deploy?.engine ?? ''}
                onChange={(_e, v) => set(['environments', i, 'deploy'], v ? { engine: v, ref: {} } : undefined)}
                style={{ width: 150 }}
              >
                <FormSelectOption value="" label="Deployed by…" />
                {engines
                  .filter(([, e]) => types.find((t) => t.name === e.type)?.canDeploy)
                  .map(([n, e]) => (
                    <FormSelectOption key={n} value={n} label={e.displayName || n} />
                  ))}
              </FormSelect>
            </FlexItem>
            <FlexItem grow={{ default: 'grow' }}>
              {env.deploy?.engine && (
                <TextInput
                  aria-label="Application"
                  placeholder="application"
                  value={env.deploy.ref?.application ?? ''}
                  onChange={(_e, v) => set(['environments', i, 'deploy', 'ref', 'application'], v)}
                />
              )}
            </FlexItem>
            <FlexItem>
              <Button
                variant="plain"
                aria-label="Remove"
                icon={<MinusCircleIcon />}
                onClick={() => set(['environments'], (spec.environments ?? []).filter((_x, j) => j !== i))}
              />
            </FlexItem>
          </Flex>
        ))}
        <Button
          variant="link"
          icon={<PlusCircleIcon />}
          onClick={() => set(['environments', (spec.environments ?? []).length], { name: `env${(spec.environments ?? []).length + 1}` })}
        >
          Add environment
        </Button>
      </FormSection>
    </Form>
  );
};
