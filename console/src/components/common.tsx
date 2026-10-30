import { Content, Label } from '@patternfly/react-core';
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
