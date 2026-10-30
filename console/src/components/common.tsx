import {
  Alert,
  Content,
  DescriptionList,
  DescriptionListDescription,
  DescriptionListGroup,
  DescriptionListTerm,
  ExpandableSection,
  Label,
  Spinner,
} from '@patternfly/react-core';
import { useState } from 'react';
import type { FC, ReactNode } from 'react';

import type { Link, State } from './types';

// Green only for success (UI rule); Waiting = a person is needed.
const COLOR: Record<State, 'green' | 'blue' | 'orange' | 'red' | 'grey'> = {
  Succeeded: 'green',
  Running: 'blue',
  Waiting: 'orange',
  Failed: 'red',
  Pending: 'grey',
  Skipped: 'grey',
};

const WORD: Record<State, string> = {
  Succeeded: 'Done',
  Running: 'Running',
  Waiting: 'Waiting',
  Failed: 'Failed',
  Pending: 'Not started',
  Skipped: 'Skipped',
};

// Tool reasons in words, shown instead of Skipped / Failed.
const REASON: Record<string, string> = {
  already_current: 'Already current',
  renovate: 'Renovate',
  no_impact: 'No impact',
  invalid_schema: 'Invalid policy',
  invalid_json: 'Invalid policy',
  missing_or_unreadable: 'No policy',
};

export const stateWord = (state: State, reason?: string) =>
  (state === 'Skipped' || state === 'Failed') && reason && REASON[reason] ? REASON[reason] : WORD[state];

export const StateLabel: FC<{ state: State; reason?: string }> = ({ state, reason }) => (
  <Label isCompact color={COLOR[state]}>
    {stateWord(state, reason)}
  </Label>
);

export const Ext: FC<{ link: Link; children?: ReactNode }> = ({ link, children }) => (
  <a href={link.url} target="_blank" rel="noopener noreferrer">
    {children ?? link.label ?? link.kind}
  </a>
);

export const Muted: FC<{ children: ReactNode }> = ({ children }) => (
  <Content component="small">{children}</Content>
);

export const when = (t?: string) =>
  t
    ? new Date(t).toLocaleString(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
    : '';

const seg = (s: string) => encodeURIComponent(s);
export const runPath = (namespace: string, name: string) => `/eagleeye/runs/${seg(namespace)}/${seg(name)}`;
export const impactPath = (namespace: string, name: string) => `/eagleeye/impact/${seg(namespace)}/${seg(name)}`;
export const chainPath = (namespace: string, name: string) => `/eagleeye/traceability/${seg(namespace)}/${seg(name)}`;
export const releasePath = (namespace: string, app: string) => `/eagleeye/releases/${seg(namespace)}/${seg(app)}`;
export const agentPath = (namespace: string, name: string) => `/eagleeye/agents/${seg(namespace)}/${seg(name)}`;
export const appPath = (namespace: string, name: string) => `/eagleeye/apps/${seg(namespace)}/${seg(name)}`;

// Tool values in words for newcomers.
export const ownerWord = (owner?: string) =>
  owner === 'ao' ? 'Automation Orchestrator' : owner === 'renovate' ? 'Renovate' : undefined;

export const mergeWord = (approval?: string) =>
  approval === 'auto_approve' ? 'Automatic' : approval === 'needs_approval' ? 'A person' : undefined;

export const outcomeWord = (outcome?: string) =>
  outcome === 'pending_mr' ? 'MR opened' : outcome === 'already_current' ? 'Already current' : undefined;

export const policyWord = (valid: boolean, error?: string) =>
  valid ? 'Valid' : (REASON[error ?? ''] ?? 'Invalid policy');

export const Links: FC<{ links?: Link[] }> = ({ links }) =>
  links && links.length > 0 ? (
    <>
      {links.map((l, i) => (
        <span key={l.url}>
          {i > 0 && ' · '}
          <Ext link={l} />
        </span>
      ))}
    </>
  ) : null;

/** Identifiers, only on demand. */
export const Details: FC<{ rows: [string, string][] }> = ({ rows }) => {
  const [open, setOpen] = useState(false);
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

export const rowsOf = (d?: Record<string, string>, prefix = ''): [string, string][] =>
  Object.entries(d ?? {}).map(([k, v]) => [prefix ? `${prefix} ${k}` : k, v]);

/** Who acted: a person, an agent, or the platform. */
export const ActorLabel: FC<{ actor?: { kind: string; who?: string } }> = ({ actor }) =>
  actor ? (
    <Label isCompact variant="outline" color={actor.kind === 'person' ? 'purple' : actor.kind === 'agent' ? 'teal' : 'grey'}>
      {actor.kind === 'person' ? 'Person' : actor.kind === 'agent' ? 'Agent' : 'Platform'}
      {actor.who ? `: ${actor.who}` : ''}
    </Label>
  ) : null;

/** Simple page states shared by every view. */
export const Loading: FC<{ error?: string; ready: boolean }> = ({ error, ready }) =>
  error ? <Alert variant="danger" isInline title={error} /> : !ready ? <Spinner size="lg" /> : null;
