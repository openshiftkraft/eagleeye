import {
  Alert,
  Breadcrumb,
  BreadcrumbItem,
  Card,
  CardBody,
  CardHeader,
  CardTitle,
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
import { useCallback } from 'react';
import type { FC } from 'react';
import { Link, useParams } from 'react-router';

import { fetchRun, usePolled } from './api';
import { Details, Ext, Links, Muted, StateLabel, appPath, chainPath, impactPath, mergeWord, rowsOf, when } from './common';
import type { AppRun, State, Step } from './types';

const VARIANT: Record<State, 'success' | 'info' | 'warning' | 'danger' | 'pending' | 'default'> = {
  Succeeded: 'success',
  Running: 'info',
  Waiting: 'warning',
  Failed: 'danger',
  Pending: 'pending',
  Skipped: 'default',
};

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
    {step.links && step.links.length > 0 && (
      <StackItem>
        <Muted>
          <Links links={step.links} />
        </Muted>
      </StackItem>
    )}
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

const stepRows = (steps: Step[]) => steps.flatMap((s) => rowsOf(s.details, s.name));

const AppCard: FC<{ ar: AppRun; namespace: string }> = ({ ar, namespace }) => {
  const merge = mergeWord(ar.policy?.approval);
  return (
    <Card isCompact>
      <CardHeader>
        <Flex alignItems={{ default: 'alignItemsCenter' }} spaceItems={{ default: 'spaceItemsSm' }}>
          <FlexItem>
            <CardTitle>
              <Link to={appPath(namespace, ar.app)}>{ar.app}</Link>
            </CardTitle>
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
                Merge: {merge.toLowerCase()}
              </Label>
            </FlexItem>
          )}
          <FlexItem>
            <Link to={chainPath(namespace, ar.app)}>Traceability chain</Link>
          </FlexItem>
        </Flex>
      </CardHeader>
      <CardBody>
        <Steps steps={ar.steps} label={ar.name} />
        <Details rows={[...rowsOf(ar.details), ...stepRows(ar.steps)]} />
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
                {run.advisory && (
                  <>
                    {' · '}
                    <Link to={impactPath(run.namespace, run.advisory.name)}>Impact</Link>
                  </>
                )}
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
                  <Details rows={[...rowsOf(run.details), ...stepRows(run.steps)]} />
                </CardBody>
              </Card>
            </StackItem>
            {run.appRuns.map((ar) => (
              <StackItem key={ar.name}>
                <AppCard ar={ar} namespace={run.namespace} />
              </StackItem>
            ))}
          </Stack>
        )}
      </PageSection>
    </>
  );
};
