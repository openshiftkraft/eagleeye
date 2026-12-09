import {
  Breadcrumb,
  BreadcrumbItem,
  Button,
  Card,
  CardBody,
  CardTitle,
  CodeBlock,
  CodeBlockCode,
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
  List,
  ListItem,
  Modal,
  ModalBody,
  ModalHeader,
  ModalVariant,
  PageSection,
  Spinner,
  Title,
} from '@patternfly/react-core';
import { DocumentTitle } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { FC, ReactNode } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';

import { usePolled } from '../api';
import { Details, Loading, Muted, StateLabel, rowsOf, when } from '../common';
import type { State } from '../types';
import { fetchDefinition, fetchFlow, fetchFlowRun, flowPath } from './api';
import type { Definition } from './api';
import type { FlowRunView, FlowStepDef, FlowView, StepView } from './api';
import { FlowGraph } from './FlowGraph';
import { fetchCve } from '../dashboard/api';
import { campaignPath } from '../dashboard/plugin';
import type { GraphStep } from './FlowGraph';

// severity for a step run more than once (matrix, retries): the one that needs attention shows
const SEVERITY: Record<State, number> = { Skipped: 0, Succeeded: 1, Pending: 2, Running: 3, Waiting: 4, Failed: 5 };
const worst = (states: State[]): State | undefined =>
  states.length ? states.reduce((a, b) => (SEVERITY[b] > SEVERITY[a] ? b : a)) : undefined;

const who = (a?: { who?: string }) => a?.who ?? '';

const subtitle = (s: FlowStepDef) => {
  if (s.delegates) return [`${s.delegates.tool} run`, s.delegates.ref].filter(Boolean).join(' · ');
  if (s.wait) return s.wait.on ? `A person · ${s.wait.on}` : 'A person';
  if (s.gate) return 'Approval';
  return s.uses ?? '';
};

const graphSteps = (flow: FlowView, run?: FlowRunView): GraphStep[] =>
  flow.graph.map((s) => ({
    id: s.id,
    name: s.name,
    subtitle: subtitle(s),
    description: s.description,
    phase: s.phase,
    dashed: !!(s.gate || s.delegates || s.wait),
    stage: s.stage,
    wait: !!s.wait,
    tags: [s.when?.length ? 'if' : '', s.matrix?.length ? 'repeats' : '', s.finally ? 'at the end' : ''].filter(Boolean),
    state: run ? worst(run.steps.filter((r) => r.step === s.id).map((r) => r.state)) : undefined,
    after: (s.after ?? []).map((a) => ({ step: a.step, label: a.label, title: a.label === 'if' ? s.when?.join(' and ') : undefined })),
  }));

/** Centres el in every box that scrolls around it (the graph's card, the console's page): across in
 *  all of them, up and down only in the graph's own box (inner), the page keeping its place. */
const centre = (el: Element, inner: Element | null) => {
  for (let box = el.parentElement; box; box = box.parentElement) {
    const st = getComputedStyle(box);
    const x = /auto|scroll/.test(st.overflowX) && box.scrollWidth > box.clientWidth;
    const y = box === inner && /auto|scroll/.test(st.overflowY) && box.scrollHeight > box.clientHeight;
    if (!x && !y) continue;
    const b = box.getBoundingClientRect();
    const r = el.getBoundingClientRect();
    box.scrollBy({
      left: x ? r.left - b.left - (box.clientWidth - r.width) / 2 : 0,
      top: y ? r.top - b.top - (box.clientHeight - r.height) / 2 : 0,
    });
  }
};

const Row: FC<{ term: string; children?: ReactNode }> = ({ term, children }) =>
  children ? (
    <DescriptionListGroup>
      <DescriptionListTerm>{term}</DescriptionListTerm>
      <DescriptionListDescription>{children}</DescriptionListDescription>
    </DescriptionListGroup>
  ) : null;

const ext = (url: string | undefined, text: ReactNode) =>
  url ? (
    <a href={url} target="_blank" rel="noopener noreferrer">
      {text}
    </a>
  ) : (
    text
  );

/** One execution of a step: what it left, where it ran. */
const Execution: FC<{ s: StepView; nested?: boolean }> = ({ s, nested }) => (
  <>
    <DescriptionList isCompact isHorizontal>
      <Row term="State">
        <StateLabel state={s.state} reason={s.reason} /> {s.reason && s.state === 'Failed' && <Muted>{s.reason}</Muted>}
      </Row>
      <Row term="Started">{when(s.startedAt)}</Row>
      <Row term="Finished">{when(s.finishedAt)}</Row>
      <Row term="Attempt">{s.attempt && s.attempt > 1 ? String(s.attempt) : undefined}</Row>
      {(s.records ?? []).map((r, i) => (
        <Row key={`${r.role}-${i}`} term={r.role === 'action' ? 'By' : r.role ? r.role[0].toUpperCase() + r.role.slice(1) : 'Record'}>
          {ext(r.url, r.title || r.url)} {r.actor?.who && <Muted>by {r.actor.who}</Muted>}
        </Row>
      ))}
      {(s.links ?? []).map((l) => (
        <Row key={l.url} term={l.kind[0].toUpperCase() + l.kind.slice(1)}>
          {ext(l.url, l.label || l.url)}
        </Row>
      ))}
      <Row term="Ran in">{s.conductor && ext(s.conductor.url, s.conductor.kind === 'tekton' ? 'Tekton' : s.conductor.kind)}</Row>
    </DescriptionList>
    {(s.children?.length ?? 0) > 0 && (
      <>
        <Title headingLevel="h4" style={{ marginTop: 12 }}>
          Inside
        </Title>
        <List isPlain>
          {s.children!.map((c) => (
            <ListItem key={c.name}>
              <StateLabel state={c.state} reason={c.reason} /> {ext(c.conductor?.url, c.title)}
            </ListItem>
          ))}
        </List>
      </>
    )}
    {!nested && (
      <Details
        rows={[
          ...rowsOf(s.ids, 'id'),
          ...rowsOf(s.inputs, 'in'),
          ...rowsOf(s.outputs, 'out'),
          ...(s.archive ? ([['archive', s.archive.name]] as [string, string][]) : []),
        ]}
      />
    )}
  </>
);

const StepPanel: FC<{ def: FlowStepDef; runs?: StepView[] }> = ({ def, runs }) => (
  <>
    <DescriptionList isCompact isHorizontal>
      <Row term="Uses">{subtitle(def)}</Row>
      <Row term="Phase">{def.phase}</Row>
      <Row term="Pipeline">{def.pipeline}</Row>
      <Row term="Runs if">{def.when?.join(' and ')}</Row>
      <Row term="Repeats for">{def.matrix?.join(', ')}</Row>
      <Row term="Leaves">{def.role}</Row>
    </DescriptionList>
    {runs && runs.length === 0 && <Muted>Not started</Muted>}
    {runs?.map((r) => (
      <div key={r.name} style={{ marginTop: 12 }}>
        <Execution s={r} />
      </div>
    ))}
  </>
);

const RunPanel: FC<{ run: FlowRunView }> = ({ run }) => (
  <>
    <DescriptionList isCompact isHorizontal>
      <Row term="State">
        <StateLabel state={run.state} />
      </Row>
      <Row term="Started by">{who(run.actor)}</Row>
      <Row term="Started">{when(run.startedAt)}</Row>
      {run.executions.map((e) => (
        <Row key={e.url ?? e.pipeline} term={e.pipeline}>
          <StateLabel state={e.state} /> {ext(e.url, 'Pipeline run')}
        </Row>
      ))}
    </DescriptionList>
    <Details rows={[...rowsOf(run.ids, 'id'), ...rowsOf(run.inputs, 'in')]} />
  </>
);

/** Where the flow is defined: each part, its YAML (read as you), and where it lives. */
const DefinitionCard: FC<{ flow: FlowView }> = ({ flow }) => {
  const [open, setOpen] = useState<{ title: string; yaml?: string; error?: string }>();
  const show = (d: Definition, i: number) => {
    setOpen({ title: d.title });
    fetchDefinition(flow.namespace, flow.name, i)
      .then((r) => setOpen({ title: r.title, yaml: r.yaml }))
      .catch((e: Error) => setOpen({ title: d.title, error: e.message }));
  };
  const defs = flow.definitions || [];
  if (!defs.length) return null;
  return (
    <Card isCompact style={{ marginTop: 'var(--pf-t--global--spacer--md)' }}>
      <CardTitle>Definition</CardTitle>
      <CardBody>
        <DescriptionList isCompact isHorizontal>
          {defs.map((d, i) => (
            <DescriptionListGroup key={`${d.kind}/${d.name ?? d.title}`}>
              <DescriptionListTerm>{d.title}</DescriptionListTerm>
              <DescriptionListDescription>
                <Flex spaceItems={{ default: 'spaceItemsMd' }}>
                  <FlexItem><Muted>{d.kind}{d.name ? ` ${d.namespace}/${d.name}` : ''}</Muted></FlexItem>
                  {d.yaml && <FlexItem><Button variant="link" isInline onClick={() => show(d, i)}>View YAML</Button></FlexItem>}
                  {d.consoleUrl && <FlexItem><Link to={d.consoleUrl}>in the console</Link></FlexItem>}
                  {d.toolUrl && <FlexItem>{ext(d.toolUrl, 'in Ansible Orchestrator')}</FlexItem>}
                  {d.gitUrl && <FlexItem>{ext(d.gitUrl, 'in git')}</FlexItem>}
                </Flex>
              </DescriptionListDescription>
            </DescriptionListGroup>
          ))}
        </DescriptionList>
      </CardBody>
      <Modal variant={ModalVariant.large} isOpen={!!open} onClose={() => setOpen(undefined)} aria-labelledby="ee-def-title">
        <ModalHeader title={open?.title} labelId="ee-def-title" />
        <ModalBody>
          {open?.error ? <Muted>{open.error}</Muted> : open?.yaml === undefined ? <Spinner size="lg" aria-label="loading" /> : (
            <CodeBlock><CodeBlockCode style={{ maxHeight: '60vh', overflow: 'auto' }}>{open.yaml}</CodeBlockCode></CodeBlock>
          )}
        </ModalBody>
      </Modal>
    </Card>
  );
};

const StagesPanel: FC<{ flow: FlowView }> = ({ flow }) => (
  <DescriptionList isCompact>
    {flow.stages.map((s) => (
      <DescriptionListGroup key={s.pipeline}>
        <DescriptionListTerm>
          {s.stage}. {s.title}
        </DescriptionListTerm>
        <DescriptionListDescription>
          {s.pipeline}
          {s.joinsOn && <Muted> · joins on {s.joinsOn}</Muted>}
          {s.startable && <Muted> · can be started here</Muted>}
        </DescriptionListDescription>
      </DescriptionListGroup>
    ))}
  </DescriptionList>
);

export const FlowPage: FC = () => {
  const { namespace = '', name = '' } = useParams();
  const [search] = useSearchParams();
  const navigate = useNavigate();
  const [selected, setSelected] = useState<string>();
  const loadFlow = useCallback(() => fetchFlow(namespace, name), [namespace, name]);
  const { data: flow, error } = usePolled(loadFlow);
  // the run shown: the one asked for, else the latest
  const runName = search.get('run') ?? (search.has('def') ? '' : flow?.runs[0]?.name) ?? '';
  const loadRun = useCallback(() => fetchFlowRun(namespace, runName), [namespace, runName]);
  const { data: run, error: runError } = usePolled(runName ? loadRun : null, 3000);
  const shown = run && run.name === runName ? run : undefined;
  // the remediation campaign this run is part of, if any: a link back to it
  const [campaign, setCampaign] = useState<string>();
  useEffect(() => {
    setCampaign(undefined);
    if (!runName) return;
    let live = true;
    fetchCve()
      .then((v) => {
        const c = v.campaigns.find((x) => x.status.runs?.includes(`${namespace}/${runName}`));
        if (live && c) setCampaign(c.name);
      })
      .catch(() => undefined);
    return () => { live = false; };
  }, [namespace, runName]);

  const steps = useMemo(() => (flow ? graphSteps(flow, shown) : []), [flow, shown]);
  const def = flow?.graph.find((s) => s.id === selected);

  // the step the run is at (running, or waiting for someone): selected and scrolled to as the run
  // moves, until another step is clicked (clicking the current one follows again)
  const current = useMemo(() => {
    const live = steps.filter((s) => s.state === 'Running' || s.state === 'Waiting');
    return live[live.length - 1]?.id;
  }, [steps]);
  const [follow, setFollow] = useState(true);
  useEffect(() => setFollow(true), [runName]);
  const graph = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!follow || !current) return;
    setSelected(current);
    const el = graph.current?.querySelector(`[data-step="${CSS.escape(current)}"]`);
    if (el) centre(el, graph.current!.parentElement);
  }, [follow, current, steps.length]);
  const select = (id: string) => {
    setFollow(id === current);
    setSelected(id);
  };

  return (
    <>
      <DocumentTitle>{name}</DocumentTitle>
      <PageSection>
        <Breadcrumb>
          <BreadcrumbItem>
            <Link to="/eagleeye/flows">Flows</Link>
          </BreadcrumbItem>
          <BreadcrumbItem isActive>{name}</BreadcrumbItem>
        </Breadcrumb>
        <Flex alignItems={{ default: 'alignItemsCenter' }} style={{ marginTop: 12 }}>
          <FlexItem>
            <Title headingLevel="h1">{name}</Title>
          </FlexItem>
          {flow && (
            <FlexItem>
              <FormSelect
                aria-label="Run"
                value={runName}
                onChange={(_e, v) => navigate(v ? flowPath(namespace, name, v) : `${flowPath(namespace, name)}?def`)}
                style={{ minWidth: 320 }}
              >
                <FormSelectOption value="" label="Definition" />
                {flow.runs.map((r) => (
                  <FormSelectOption key={r.name} value={r.name} label={[when(r.startedAt), who(r.actor), r.state].filter(Boolean).join(' · ')} />
                ))}
              </FormSelect>
            </FlexItem>
          )}
          {campaign && (
            <FlexItem>
              <Link to={campaignPath(namespace, runName)}>Campaign {campaign}</Link>
            </FlexItem>
          )}
        </Flex>
      </PageSection>
      <PageSection>
        <Loading error={error ?? runError} ready={!!flow} />
        {flow && (
          <>
            <Card isCompact>
              <CardBody style={{ overflow: 'auto', maxHeight: '45vh' }}>
                <div ref={graph}>
                  <FlowGraph steps={steps} selected={selected} onSelect={select} states={!!runName} />
                </div>
              </CardBody>
            </Card>
            <Grid hasGutter style={{ marginTop: 16 }}>
              <GridItem lg={6}>
                <Card isCompact>
                  <CardTitle>{def ? def.name : 'Step'}</CardTitle>
                  <CardBody>
                    {def ? (
                      <StepPanel def={def} runs={runName ? (shown?.steps.filter((r) => r.step === def.id) ?? []) : undefined} />
                    ) : (
                      <Muted>Select a step</Muted>
                    )}
                  </CardBody>
                </Card>
              </GridItem>
              <GridItem lg={6}>
                <Card isCompact>
                  <CardTitle>{shown ? 'Run' : 'Stages'}</CardTitle>
                  <CardBody>{shown ? <RunPanel run={shown} /> : <StagesPanel flow={flow} />}</CardBody>
                </Card>
              </GridItem>
            </Grid>
            <DefinitionCard flow={flow} />
          </>
        )}
      </PageSection>
    </>
  );
};
