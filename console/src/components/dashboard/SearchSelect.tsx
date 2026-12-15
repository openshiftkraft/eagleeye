import {
  MenuToggle, Select, SelectList, SelectOption, TextInputGroup, TextInputGroupMain,
} from '@patternfly/react-core';
import { useState } from 'react';
import type { FC, ReactNode } from 'react';

import type { AppSummary, ChainRelease } from './types';

export type SearchItem = {
  value: string;
  label: ReactNode;
  /** What the closed toggle shows for the selected item. */
  text: string;
  description?: string;
  /** Extra words the search matches besides text and description. */
  keywords?: string[];
};

/** A select you can type into: every word typed must appear in the item's text, description or keywords. */
export const SearchSelect: FC<{
  items: SearchItem[]; value?: string; onPick: (value: string) => void; placeholder: string; ariaLabel: string;
  width?: number;
}> = ({ items, value, onPick, placeholder, ariaLabel, width = 360 }) => {
  const [open, setOpen] = useState(false);
  const [q, setQ] = useState('');
  const current = items.find((i) => i.value === value);
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  const found = items.filter((i) => {
    const hay = [i.value, i.text, i.description, ...(i.keywords || [])].join(' ').toLowerCase();
    return words.every((w) => hay.includes(w));
  });
  const close = () => { setOpen(false); setQ(''); };
  return (
    <Select isOpen={open} selected={value} onOpenChange={(o) => (o ? setOpen(true) : close())}
      onSelect={(_e, v) => { onPick(v as string); close(); }}
      toggle={(ref) => (
        <MenuToggle ref={ref} variant="typeahead" isExpanded={open} onClick={() => setOpen(!open)} style={{ width }}>
          <TextInputGroup isPlain>
            <TextInputGroupMain autoComplete="off" aria-label={ariaLabel} placeholder={placeholder}
              value={open ? q : current?.text || ''}
              onClick={() => setOpen(true)} onChange={(_e, v) => { setQ(v); setOpen(true); }} />
          </TextInputGroup>
        </MenuToggle>
      )}>
      <SelectList style={{ maxHeight: 420, overflowY: 'auto' }}>
        {found.length ? found.map((i) => (
          <SelectOption key={i.value} value={i.value} description={i.description}>{i.label}</SelectOption>
        )) : <SelectOption isDisabled>Nothing matches “{q}”</SelectOption>}
      </SelectList>
    </Select>
  );
};

/** Pick several items, searchable like SearchSelect; the menu stays open while ticking. */
export const MultiPicker: FC<{
  items: SearchItem[]; values: string[]; onChange: (values: string[]) => void; placeholder: string; ariaLabel: string;
  width?: number;
}> = ({ items, values, onChange, placeholder, ariaLabel, width = 260 }) => {
  const [open, setOpen] = useState(false);
  const [q, setQ] = useState('');
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  const found = items.filter((i) => {
    const hay = [i.value, i.text, i.description, ...(i.keywords || [])].join(' ').toLowerCase();
    return words.every((w) => hay.includes(w));
  });
  const picked = items.filter((i) => values.includes(i.value)).map((i) => i.text);
  const close = () => { setOpen(false); setQ(''); };
  return (
    <Select isOpen={open} role="menu" onOpenChange={(o) => (o ? setOpen(true) : close())}
      onSelect={(_e, v) => onChange(values.includes(v as string) ? values.filter((x) => x !== v) : [...values, v as string])}
      toggle={(ref) => (
        <MenuToggle ref={ref} variant="typeahead" isExpanded={open} onClick={() => setOpen(!open)} style={{ width }}>
          <TextInputGroup isPlain>
            <TextInputGroupMain autoComplete="off" aria-label={ariaLabel}
              placeholder={picked.length ? picked.join(', ') : placeholder}
              value={q} onClick={() => setOpen(true)} onChange={(_e, v) => { setQ(v); setOpen(true); }} />
          </TextInputGroup>
        </MenuToggle>
      )}>
      <SelectList style={{ maxHeight: 420, overflowY: 'auto' }}>
        {found.length ? found.map((i) => (
          <SelectOption key={i.value} value={i.value} description={i.description} hasCheckbox isSelected={values.includes(i.value)}>
            {i.label}
          </SelectOption>
        )) : <SelectOption isDisabled>Nothing matches “{q}”</SelectOption>}
      </SelectList>
    </Select>
  );
};

/** The app shown when none is chosen: the GitOps Promoter one for now. */
export const defaultApp = (apps?: AppSummary[]) =>
  (apps?.find((a) => a.promotion === 'gitops-promoter') || apps?.[0])?.name;

/** Pick an application, searchable by name, GitLab project and environments. With namesOnly, the
 * list shows the app names alone (the namespace only where two apps share a name). */
export const AppPicker: FC<{ apps: AppSummary[]; value?: string; onPick: (app: string) => void; namesOnly?: boolean }> = ({
  apps, value, onPick, namesOnly,
}) => {
  const short = (a: AppSummary) => a.name.split('~')[0];
  const shared = (a: AppSummary) => apps.filter((x) => short(x) === short(a)).length > 1;
  return (
    <SearchSelect ariaLabel="Application" placeholder="Search applications" width={300} value={value} onPick={onPick}
      items={apps.map((a) => {
        const name = namesOnly && !shared(a) ? short(a) : a.displayName;
        const details = [a.gitlabProject, a.environments.map((e) => e.name).join(' → '),
          a.promotion === 'gitops-promoter' ? 'GitOps Promoter' : null].filter(Boolean).join(' · ');
        return namesOnly
          ? { value: a.name, text: name, label: name, keywords: [details] }
          : { value: a.name, text: a.displayName, label: a.displayName, description: details };
      })} />
  );
};

const releaseDate = (at?: string | null) =>
  at ? new Date(at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }) : '';

/** Pick a release: newest commit first, searchable by commit, title, author, state or environment. */
export const ReleasePicker: FC<{ releases: ChainRelease[]; value?: string; onPick: (sha: string) => void }> = ({
  releases, value, onPick,
}) => (
  <SearchSelect ariaLabel="Release" placeholder="Search commit, title, author, state" width={460} value={value} onPick={onPick}
    items={releases.map((r) => ({
      value: r.sha, text: `${r.short} · ${r.title || ''}`, label: <><code>{r.short}</code> {r.title}</>,
      description: `${releaseDate(r.at)} · ${r.author || '?'} · ${r.state === 'superseded' ? 'delivered in a later release' : r.state}${r.envs.length ? ` (${r.envs.join(', ')})` : ''}`,
    }))} />
);
