import {
  Alert,
  Button,
  Card,
  CardBody,
  CardHeader,
  CardTitle,
  DescriptionList,
  DescriptionListDescription,
  DescriptionListGroup,
  DescriptionListTerm,
  Flex,
  FlexItem,
  FormSelect,
  FormSelectOption,
  Grid,
  GridItem,
  Label,
  List,
  ListItem,
  PageSection,
  TextInput,
  ToggleGroup,
  ToggleGroupItem,
} from '@patternfly/react-core';
import { DocumentTitle, ListPageHeader, YAMLEditor } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { FC, ReactNode } from 'react';

import {
  checkWorkflow,
  fetchEngineTypes,
  fetchTemplateYAML,
  fetchWorkflowTemplates,
  saveTemplate,
  type EngineType,
  type FlowCheck,
  type FlowStep,
  type WorkflowSpec,
  type WorkflowTemplate,
} from './api';
import { addStep, connect, ensureEngines, freeId, parseSpec } from './edit';
import { FlowGraph } from './FlowGraph';
import type { EdgeRef } from './FlowGraph';
import { StepForm, TransitionForm, WorkflowForm } from './Forms';
import { Palette, templateOffers, toolOffers } from './Palette';
import type { Offer } from './Palette';
import { replaceStep, stepYaml } from './stepYaml';

const NEW = '';

const blank = `apiVersion: eagleeye.io/v1alpha1
kind: Workflow
metadata:
  name: my-workflow
spec:
  title: My workflow
  engines:
    tekton: {type: tekton, displayName: Tekton}
  steps:
    - id: build
      name: Build
      run: {engine: tekton, ref: {pipeline: build}}
`;

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

const Code: FC<{ children?: string }> = ({ children }) =>
  children ? <code style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>{children}</code> : null;

const binding = (spec: WorkflowSpec, b?: { engine: string; ref?: Record<string, string> }) =>
  b ? `${spec.engines?.[b.engine]?.displayName || b.engine}: ${Object.entries(b.ref ?? {}).map(([k, v]) => `${k} ${v}`).join(', ')}` : '';

const Row: FC<{ term: string; children: ReactNode }> = ({ term, children }) =>
  children ? (
    <DescriptionListGroup>
      <DescriptionListTerm>{term}</DescriptionListTerm>
      <DescriptionListDescription>{children}</DescriptionListDescription>
    </DescriptionListGroup>
  ) : null;

const StepDetails: FC<{ spec: WorkflowSpec; step: FlowStep }> = ({ spec, step }) => (
  <DescriptionList isCompact isHorizontal>
    <Row term="Step">
      {step.name} <Label isCompact>{step.id}</Label>
    </Row>
    <Row term="Runs">{binding(spec, step.run)}</Row>
    <Row term="Watches">
      {step.observe && (
        <>
          {binding(spec, { engine: step.observe.engine })} {step.observe.object} <Code>{step.observe.match}</Code>
        </>
      )}
    </Row>
    <Row term="Gate">
      {step.gate && (
        <>
          {step.gate.kind}, {binding(spec, step.gate)} {step.gate.when && <>when <Code>{step.gate.when}</Code></>}
        </>
      )}
    </Row>
    <Row term="Repeats for">{step.forEach && <Code>{step.forEach}</Code>}</Row>
    <Row term="State">
      {step.state && (
        <List isPlain>
          {Object.entries(step.state).map(([k, v]) => (
            <ListItem key={k}>
              {k}: <Code>{v}</Code>
            </ListItem>
          ))}
        </List>
      )}
    </Row>
    <Row term="Records">
      {step.record && (
        <List isPlain>
          {step.record.role && <ListItem>role: {step.record.role}</ListItem>}
          {(['title', 'actor', 'url'] as const).map(
            (k) =>
              step.record?.[k] && (
                <ListItem key={k}>
                  {k}: <Code>{step.record[k]}</Code>
                </ListItem>
              ),
          )}
          {Object.entries(step.record.fields ?? {}).map(([k, v]) => (
            <ListItem key={k}>
              {k}: <Code>{v}</Code>
            </ListItem>
          ))}
        </List>
      )}
    </Row>
    <Row term="Next">
      {(step.next ?? []).length > 0 ? (
        <List isPlain>
          {(step.next ?? []).map((n) => (
            <ListItem key={n.to + (n.when ?? '')}>
              {spec.steps?.find((s) => s.id === n.to)?.name ?? n.to}
              {n.when ? (
                <>
                  {' '}
                  when <Code>{n.when}</Code>
                </>
              ) : (
                (step.next ?? []).length > 1 && ' (otherwise)'
              )}
            </ListItem>
          ))}
        </List>
      ) : (
        'End'
      )}
    </Row>
  </DescriptionList>
);

const WorkflowDetails: FC<{ spec: WorkflowSpec }> = ({ spec }) => (
  <DescriptionList isCompact isHorizontal>
    <Row term="Title">{spec.title}</Row>
    <Row term="Description">{spec.description}</Row>
    <Row term="Tools">
      {Object.keys(spec.engines ?? {}).length > 0 && (
        <List isPlain>
          {Object.entries(spec.engines).map(([n, e]) => (
            <ListItem key={n}>
              {e.displayName || n} <Label isCompact>{e.type}</Label>
            </ListItem>
          ))}
        </List>
      )}
    </Row>
    <Row term="Inputs">
      {(spec.inputs ?? []).map((i) => `${i.title || i.name}${i.required ? ' (required)' : ''}`).join(', ')}
    </Row>
    <Row term="Environments">
      {(spec.environments ?? []).length > 0 && (
        <List isPlain>
          {(spec.environments ?? []).map((e) => (
            <ListItem key={e.name}>
              {e.name}
              {e.deploy?.engine && <>, {binding(spec, e.deploy)}</>}
            </ListItem>
          ))}
        </List>
      )}
    </Row>
    <Row term="Steps">{String(spec.steps?.length ?? 0)}</Row>
  </DescriptionList>
);

export const WorkflowDesignerPage: FC = () => {
  const [templates, setTemplates] = useState<WorkflowTemplate[]>([]);
  const [current, setCurrent] = useState(NEW);
  const [yaml, setYaml] = useState(blank);
  const [check, setCheck] = useState<FlowCheck>();
  const [error, setError] = useState<string>();
  const [selected, setSelected] = useState<string>();
  const [saveNs, setSaveNs] = useState('eagleeye-system');
  const [saveName, setSaveName] = useState('');
  const [saved, setSaved] = useState<string>();
  // the selected step's YAML, edited on its own and put back in the workflow
  const [stepText, setStepText] = useState('');
  const [stepError, setStepError] = useState<string>();
  // set while the change comes from the step's own editor: its text is already right
  const fromStepEditor = useRef(false);
  const seq = useRef(0);
  const [mode, setMode] = useState<'view' | 'edit'>('view');
  const [types, setTypes] = useState<EngineType[]>([]);
  const [templateSpecs, setTemplateSpecs] = useState<{ name: string; spec: WorkflowSpec }[]>([]);
  const [selectedEdge, setSelectedEdge] = useState<EdgeRef>();

  useEffect(() => {
    if (fromStepEditor.current) {
      fromStepEditor.current = false;
      return;
    }
    setStepError(undefined);
    if (!selected) return;
    const t = stepYaml(yaml, selected);
    if (t !== undefined) setStepText(t);
  }, [selected, yaml]);

  useEffect(() => {
    fetchEngineTypes()
      .then(setTypes)
      .catch((e) => setError(errText(e)));
  }, []);

  // the templates' steps, offered in the palette
  useEffect(() => {
    Promise.all(
      templates.map((t) =>
        fetchTemplateYAML(t.namespace, t.name).then((y) => ({ name: t.name, spec: parseSpec(y) })),
      ),
    )
      .then((all) => setTemplateSpecs(all.filter((x): x is { name: string; spec: WorkflowSpec } => !!x.spec)))
      .catch(() => setTemplateSpecs([]));
  }, [templates]);

  const edit = (v: string) => {
    if (!selected) {
      setYaml(v);
      return;
    }
    setStepText(v);
    const res = replaceStep(yaml, selected, v);
    if (res.error || !res.yaml) {
      setStepError(res.error);
      return;
    }
    setStepError(undefined);
    fromStepEditor.current = true;
    setYaml(res.yaml);
    if (res.id && res.id !== selected) setSelected(res.id);
  };

  const select = (id: string) => {
    setSelectedEdge(undefined);
    setSelected(id === selected ? undefined : id);
  };
  const selectEdge = (e: EdgeRef) => {
    setSelected(undefined);
    setSelectedEdge(e);
  };

  const loadTemplates = useCallback(
    () =>
      fetchWorkflowTemplates()
        .then(setTemplates)
        .catch((e) => setError(errText(e))),
    [],
  );

  useEffect(() => {
    loadTemplates();
  }, [loadTemplates]);

  // check the YAML a moment after typing stops; only the latest answer counts
  useEffect(() => {
    const n = ++seq.current;
    const t = setTimeout(() => {
      checkWorkflow(yaml)
        .then((c) => {
          if (n !== seq.current) return;
          setCheck(c);
          setError(undefined);
          if (c.name && !saveName) setSaveName(c.name);
        })
        .catch((e) => n === seq.current && setError(errText(e)));
    }, 400);
    return () => clearTimeout(t);
  }, [yaml]); // eslint-disable-line react-hooks/exhaustive-deps

  const open = (key: string) => {
    setCurrent(key);
    setSelected(undefined);
    setSaved(undefined);
    if (key === NEW) {
      setYaml(blank);
      setSaveName('');
      return;
    }
    const [ns, name] = key.split('/');
    fetchTemplateYAML(ns, name)
      .then((y) => {
        setYaml(y);
        setSaveNs(ns);
        setSaveName(name);
      })
      .catch((e) => setError(errText(e)));
  };

  const save = () => {
    setSaved(undefined);
    saveTemplate(saveNs, saveName, yaml)
      .then((c) => {
        setCheck(c);
        if (c.valid) {
          setSaved(`${saveNs}/${saveName}`);
          setCurrent(`${saveNs}/${saveName}`);
          loadTemplates();
        }
      })
      .catch((e) => setError(errText(e)));
  };

  // the graph and forms follow the YAML as typed; the server's check gives the problems
  const live = useMemo(() => parseSpec(yaml), [yaml]);
  const spec = live ?? check?.spec;
  const step = spec?.steps?.find((s) => s.id === selected);
  const tools = useMemo(() => toolOffers(types, live), [types, live]);
  const fromTemplates = useMemo(() => templateOffers(templateSpecs, live), [templateSpecs, live]);

  const add = (o: Offer, after = selected) => {
    let y = ensureEngines(yaml, o.engines);
    const id = freeId(parseSpec(y), o.step.id);
    y = addStep(y, { ...o.step, id }, after);
    setYaml(y);
    setSelectedEdge(undefined);
    setSelected(id);
  };
  const dropOffer = (key: string, after?: string) => {
    const o = [...tools, ...fromTemplates].find((x) => x.key === key);
    if (o) add(o, after);
  };

  return (
    <>
      <DocumentTitle>Workflows</DocumentTitle>
      <ListPageHeader title="Workflows" />
      <PageSection>
        <Flex alignItems={{ default: 'alignItemsFlexEnd' }} spaceItems={{ default: 'spaceItemsMd' }}>
          <FlexItem>
            <FormSelect
              value={current}
              onChange={(_e, v) => open(v)}
              aria-label="Workflow"
              style={{ minWidth: 340 }}
            >
              <FormSelectOption value={NEW} label="New workflow" />
              {templates.map((t) => (
                <FormSelectOption
                  key={`${t.namespace}/${t.name}`}
                  value={`${t.namespace}/${t.name}`}
                  label={`${t.title || t.name} (${t.namespace}/${t.name})`}
                />
              ))}
            </FormSelect>
          </FlexItem>
          <FlexItem>
            {check &&
              (check.valid ? (
                <Label color="blue">Valid</Label>
              ) : (
                <Label color="red">
                  {check.errors.length} problem{check.errors.length === 1 ? '' : 's'}
                </Label>
              ))}
          </FlexItem>
          <FlexItem align={{ default: 'alignRight' }}>
            <Flex spaceItems={{ default: 'spaceItemsSm' }}>
              <TextInput aria-label="Namespace" value={saveNs} onChange={(_e, v) => setSaveNs(v)} style={{ width: 170 }} />
              <TextInput aria-label="Template name" value={saveName} onChange={(_e, v) => setSaveName(v)} style={{ width: 220 }} />
              <Button variant="primary" onClick={save} isDisabled={!check?.valid || !saveName || !saveNs}>
                Save template
              </Button>
            </Flex>
          </FlexItem>
        </Flex>
        {saved && (
          <Alert isInline isPlain variant="success" title={`Saved ${saved}`} style={{ marginTop: 8 }} />
        )}
        {error && <Alert isInline variant="danger" title={error} style={{ marginTop: 8 }} />}
      </PageSection>

      <PageSection>
        <Card>
          <CardHeader
            actions={{
              actions: (
                <ToggleGroup aria-label="Mode" isCompact>
                  <ToggleGroupItem text="View" isSelected={mode === 'view'} onChange={() => setMode('view')} />
                  <ToggleGroupItem text="Edit" isSelected={mode === 'edit'} onChange={() => setMode('edit')} />
                </ToggleGroup>
              ),
              hasNoOffset: true,
            }}
          >
            <CardTitle>{spec?.title || check?.name || 'Flow'}</CardTitle>
          </CardHeader>
          <CardBody style={{ height: '42vh', minHeight: 260 }}>
            <Flex flexWrap={{ default: 'nowrap' }} style={{ height: '100%' }} alignItems={{ default: 'alignItemsStretch' }}>
              {mode === 'edit' && <Palette tools={tools} templates={fromTemplates} onAdd={(o) => add(o)} />}
              <FlexItem grow={{ default: 'grow' }} style={{ overflow: 'auto', height: '100%' }}>
                {spec && (
                  <FlowGraph
                    spec={spec}
                    selected={selected}
                    onSelect={select}
                    editing={mode === 'edit'}
                    selectedEdge={selectedEdge}
                    onSelectEdge={selectEdge}
                    onConnect={(from, to) => setYaml(connect(yaml, from, to))}
                    onDropOffer={dropOffer}
                  />
                )}
              </FlexItem>
            </Flex>
          </CardBody>
        </Card>
      </PageSection>

      <PageSection>
        <Grid hasGutter>
          <GridItem lg={5}>
            <Card isFullHeight>
              <CardHeader>
                <CardTitle>{selectedEdge ? 'Transition' : step ? 'Step' : 'Workflow'}</CardTitle>
              </CardHeader>
              <CardBody style={mode === 'edit' ? { overflowY: 'auto', maxHeight: 560 } : undefined}>
                {spec &&
                  (mode === 'edit' ? (
                    selectedEdge ? (
                      <TransitionForm
                        yaml={yaml}
                        spec={spec}
                        types={types}
                        onYaml={setYaml}
                        edge={selectedEdge}
                        onDone={() => setSelectedEdge(undefined)}
                      />
                    ) : step ? (
                      <StepForm yaml={yaml} spec={spec} types={types} onYaml={setYaml} step={step} onSelect={setSelected} />
                    ) : (
                      <WorkflowForm yaml={yaml} spec={spec} types={types} onYaml={setYaml} />
                    )
                  ) : step ? (
                    <StepDetails spec={spec} step={step} />
                  ) : (
                    <WorkflowDetails spec={spec} />
                  ))}
              </CardBody>
            </Card>
          </GridItem>
          <GridItem lg={7}>
            <Card isFullHeight>
              <CardHeader
                actions={
                  selected
                    ? {
                        actions: (
                          <Button variant="link" isInline onClick={() => setSelected(undefined)}>
                            Whole workflow
                          </Button>
                        ),
                        hasNoOffset: true,
                      }
                    : undefined
                }
              >
                <CardTitle>{selected ? `YAML · ${step?.name ?? selected}` : 'YAML'}</CardTitle>
              </CardHeader>
              <CardBody>
                {/* the editor fills its container: give it a real height */}
                <div style={{ height: 460 }}>
                  <YAMLEditor
                    value={selected ? stepText : yaml}
                    onChange={(v: string) => edit(v ?? '')}
                    minHeight="460px"
                    height="460px"
                  />
                </div>
                {stepError && (
                  <List style={{ marginTop: 12 }}>
                    <ListItem>
                      <Label color="red" isCompact>
                        Error
                      </Label>{' '}
                      {stepError}
                    </ListItem>
                  </List>
                )}
                {check && (check.errors.length > 0 || check.warnings.length > 0) && (
                  <List style={{ marginTop: 12 }}>
                    {check.errors.map((e) => (
                      <ListItem key={e}>
                        <Label color="red" isCompact>
                          Error
                        </Label>{' '}
                        {e}
                      </ListItem>
                    ))}
                    {check.warnings.map((w) => (
                      <ListItem key={w}>
                        <Label color="orange" isCompact>
                          Warning
                        </Label>{' '}
                        {w}
                      </ListItem>
                    ))}
                  </List>
                )}
              </CardBody>
            </Card>
          </GridItem>
        </Grid>
      </PageSection>
    </>
  );
};
