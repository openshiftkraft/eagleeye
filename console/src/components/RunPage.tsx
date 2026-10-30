import {
  Alert,
  Breadcrumb,
  BreadcrumbItem,
  Card,
  CardBody,
  CardHeader,
  CardTitle,
  DescriptionList,
  DescriptionListDescription,
  DescriptionListGroup,
  DescriptionListTerm,
  ExpandableSection,
  Flex,
  FlexItem,
  Label,
  PageSection,
  ProgressStep,
  ProgressStepper,
  Spinner,
  Stack,
  StackItem,
  Title,
} from '@patternfly/react-core';
import { DocumentTitle } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback, useState } from 'react';
import type { FC } from 'react';
import { Link, useParams } from 'react-router';

import { fetchRun, usePolled } from './api';
import { Ext, Muted, StateLabel, when } from './common';
import type { AppRun, State, Step } from './types';

const VARIANT: Record<State, 'success' | 'info' | 'warning' | 'danger' | 'pending' | 'default'> = {
  Succeeded: 'success',
  Running: 'info',
  Waiting: 'warning',
  Failed: 'danger',
  Pending: 'pending',
  Skipped: 'default',
};

const Links: FC<{ step: Step }> = ({ step }) =>
  step.links && step.links.length > 0 ? (
    <Muted>
      {step.links.map((l, i) => (
        <span key={l.url}>
          {i > 0 && ' · '}
          <Ext link={l} />
        </span>
      ))}
    </Muted>
  ) : null;

const StepBody: FC<{ step: Step }> = ({ step }) => (
  <Stack>
    <StackItem>
      <StateLabel state={step.state} reason={step.reason} />
    </StackItem>
    {step.by && (
      <StackItem>
        <Muted>by {step.by}</Muted>
      </StackItem>
    )}
    {step.summary && (
      <StackItem>
        <Muted>{step.summary}</Muted>
      </StackItem>
    )}
    {step.items?.map((it) => (
      <StackItem key={it.name}>
        <Muted>
          {it.links?.[0] ? <Ext link={it.links[0]}>{it.name}</Ext> : it.name}{' '}
          <StateLabel state={it.state} />
        </Muted>
      </StackItem>
    ))}
    <StackItem>
      <Links step={step} />
    </StackItem>
  </Stack>
);

const Steps: FC<{ steps: Step[]; label: string }> = ({ steps, label }) => (
  <ProgressStepper aria-label={label}>
    {steps.map((s) => (
      <ProgressStep
        key={s.name}
        id={`${label}-${s.name}`}
        titleId={`${label}-${s.name}-title`}
        variant={VARIANT[s.state]}
        isCurrent={s.state === 'Running' || s.state === 'Waiting'}
        description={<StepBody step={s} />}
      >
        {s.name}
      </ProgressStep>
    ))}
  </ProgressStepper>
);

/** Identifiers of the run or app and of each step, only on demand. */
const Details: FC<{ own?: Record<string, string>; steps: Step[] }> = ({ own, steps }) => {
  const [open, setOpen] = useState(false);
  const rows: [string, string][] = [
    ...Object.entries(own ?? {}),
    ...steps.flatMap((s) => Object.entries(s.details ?? {}).map(([k, v]) => [`${s.name} ${k}`, v] as [string, string])),
  ];
  if (rows.length === 0) return null;
  return (
    <ExpandableSection toggleText="Details" isExpanded={open} onToggle={(_e, v) => setOpen(v)}>
      <DescriptionList isCompact isHorizontal>
        {rows.map(([k, v]) => (
          <DescriptionListGroup key={k}>
            <DescriptionListTerm>{k}</DescriptionListTerm>
            <DescriptionListDescription>
              <code>{v}</code>
            </DescriptionListDescription>
          </DescriptionListGroup>
        ))}
      </DescriptionList>
    </ExpandableSection>
  );
};

const mergeWord = (approval?: string) =>
  approval === 'auto_approve' ? 'Merge: automatic' : approval === 'needs_approval' ? 'Merge: a person' : undefined;

const AppCard: FC<{ ar: AppRun }> = ({ ar }) => {
  const merge = mergeWord(ar.policy?.approval);
  return (
    <Card isCompact>
      <CardHeader>
        <Flex alignItems={{ default: 'alignItemsCenter' }} spaceItems={{ default: 'spaceItemsSm' }}>
          <FlexItem>
            <CardTitle>{ar.app}</CardTitle>
          </FlexItem>
          <FlexItem>
            <StateLabel state={ar.state} reason={ar.reason} />
          </FlexItem>
          {ar.policy?.remediationOwner === 'renovate' && (
            <FlexItem>
              <Label isCompact variant="outline">
                Owner: Renovate
              </Label>
            </FlexItem>
          )}
          {merge && (
            <FlexItem>
              <Label isCompact variant="outline">
                {merge}
              </Label>
            </FlexItem>
          )}
        </Flex>
      </CardHeader>
      <CardBody>
        <Steps steps={ar.steps} label={ar.name} />
        <Details own={ar.details} steps={ar.steps} />
      </CardBody>
    </Card>
  );
};

export const RunPage: FC = () => {
  const { namespace = '', name = '' } = useParams();
  const load = useCallback(() => fetchRun(namespace, name), [namespace, name]);
  const { data: run, error } = usePolled(load);

  return (
    <>
      <DocumentTitle>{run?.title ?? 'Run'}</DocumentTitle>
      <PageSection>
        <Breadcrumb>
          <BreadcrumbItem>
            <Link to="/eagleeye/runs">Runs</Link>
          </BreadcrumbItem>
          <BreadcrumbItem isActive>{run?.title ?? name}</BreadcrumbItem>
        </Breadcrumb>
      </PageSection>
      <PageSection>
        {error && <Alert variant="danger" isInline title={error} />}
        {!run && !error && <Spinner size="lg" />}
        {run && (
          <Stack hasGutter>
            <StackItem>
              <Flex alignItems={{ default: 'alignItemsCenter' }} spaceItems={{ default: 'spaceItemsMd' }}>
                <FlexItem>
                  <Title headingLevel="h1">{run.title}</Title>
                </FlexItem>
                <FlexItem>
                  <StateLabel state={run.state} reason={run.reason} />
                </FlexItem>
                {run.advisory?.cve && (
                  <FlexItem>
                    <Label isCompact variant="outline">
                      {run.advisory.cve}
                    </Label>
                  </FlexItem>
                )}
              </Flex>
              <Muted>
                {when(run.startedAt)}
                {run.finishedAt && ` – ${when(run.finishedAt)}`}
                {run.links?.map((l) => (
                  <span key={l.url}>
                    {' · '}
                    <Ext link={l} />
                  </span>
                ))}
              </Muted>
            </StackItem>
            <StackItem>
              <Card isCompact>
                <CardHeader>
                  <CardTitle>Run</CardTitle>
                </CardHeader>
                <CardBody>
                  <Steps steps={run.steps} label="run" />
                  <Details own={run.details} steps={run.steps} />
                </CardBody>
              </Card>
            </StackItem>
            {run.appRuns.map((ar) => (
              <StackItem key={ar.name}>
                <AppCard ar={ar} />
              </StackItem>
            ))}
          </Stack>
        )}
      </PageSection>
    </>
  );
};
