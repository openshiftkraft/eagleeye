import { Button, Content, Label, Modal, ModalBody, ModalHeader, Spinner } from '@patternfly/react-core';
import { Fragment, useEffect, useRef, useState } from 'react';
import type { FC } from 'react';
import { fetchRunLive } from './api';
import type { LiveLine } from './api';

const KIND: Record<string, string> = {
  prompt: 'Prompt', agent: 'Agent', thinking: 'Thinking', tool: 'Tool', step: 'Step', idle: 'Idle', error: 'Error',
};

/** One line of what the agent does: when, what, and for a tool its result. */
const Line: FC<{ l: LiveLine }> = ({ l }) => {
  const failed = l.kind === 'error' || l.state === 'failed' || (l.state === 'done' && l.exit !== undefined && l.exit !== 0);
  const quiet = l.kind === 'step' || l.kind === 'idle' || l.kind === 'thinking';
  return (
    <div style={{ display: 'flex', gap: 'var(--pf-t--global--spacer--sm)', padding: '2px 0', alignItems: 'baseline' }}>
      <Content component="small" style={{ flex: '0 0 auto', fontFamily: 'var(--pf-t--global--font--family--mono)' }}>{l.at}</Content>
      <span style={{ flex: '0 0 5.5em' }}>
        {l.kind === 'tool'
          ? <Label isCompact color={failed ? 'red' : l.state === 'running' ? 'blue' : 'grey'}>{l.tool || 'tool'}</Label>
          : <Content component="small"><b>{KIND[l.kind || ''] || l.kind}</b></Content>}
      </span>
      <div style={{ minWidth: 0, flex: 1 }}>
        <div style={{
          whiteSpace: 'pre-wrap', wordBreak: 'break-word',
          fontFamily: l.kind === 'tool' ? 'var(--pf-t--global--font--family--mono)' : undefined,
          fontStyle: l.kind === 'thinking' ? 'italic' : undefined,
          color: failed ? 'var(--pf-t--global--text--color--status--danger--default)'
            : quiet ? 'var(--pf-t--global--text--color--subtle)' : undefined,
        }}>
          {l.text}
          {l.kind === 'tool' && l.state === 'running' && <> <Spinner size="sm" aria-label="running" /></>}
          {l.kind === 'tool' && l.state !== 'running' && (
            <Content component="small">
              {' '}{failed ? 'failed' : 'done'}{l.seconds !== undefined ? ` · ${l.seconds} s` : ''}
              {l.exit !== undefined && l.exit !== 0 ? ` · exit ${l.exit}` : ''}
            </Content>
          )}
        </div>
        {l.output && l.state !== 'running' && (
          <pre style={{
            margin: '2px 0 0', whiteSpace: 'pre-wrap', wordBreak: 'break-word',
            fontSize: 'var(--pf-t--global--font--size--body--sm)', color: 'var(--pf-t--global--text--color--subtle)',
          }}>{l.output}</pre>
        )}
      </div>
    </div>
  );
};

/** What the agent of run (namespace/name) does as it happens: a link opening its live log, read
 *  every 2 s while the run goes on (the flow's eagleeye.io/live lines). */
export const AgentLive: FC<{ run: string; label?: string; title?: string; inline?: boolean }> = ({ run, label = 'Live', title, inline }) => {
  const [open, setOpen] = useState(false);
  const [lines, setLines] = useState<LiveLine[]>([]);
  const [running, setRunning] = useState(true);
  const [name, setName] = useState<string>();
  const [err, setErr] = useState<string>();
  const next = useRef(0);
  const pane = useRef<HTMLDivElement>(null);
  const follow = useRef(true);
  useEffect(() => {
    if (!open) return undefined;
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    const read = () => fetchRunLive(run, next.current).then((v) => {
      if (!live) return;
      setErr(undefined);
      if (v.title) setName(v.title);
      if (v.lines.length) {
        next.current = v.next;
        setLines((ls) => [...ls, ...v.lines]);
      }
      setRunning(v.running);
      if (v.running) timer = setTimeout(read, 2000);
    }).catch((e: Error) => {
      if (!live) return;
      setErr(e.message);
      timer = setTimeout(read, 5000);
    });
    read();
    return () => { live = false; clearTimeout(timer); };
  }, [open, run]);
  // keep the newest line in view, unless the person scrolled up to read
  useEffect(() => {
    const el = pane.current;
    if (el && follow.current) el.scrollTop = el.scrollHeight;
  }, [lines]);
  const id = `live-${run.replace(/[^a-z0-9]/gi, '-')}`;
  return (
    <>
      {inline
        ? <Button variant="link" isInline onClick={() => setOpen(true)}>{label}</Button>
        : <div><Button variant="link" isInline onClick={() => setOpen(true)}>{label}</Button></div>}
      <Modal variant="large" isOpen={open} onClose={() => setOpen(false)} aria-labelledby={id}>
        <ModalHeader labelId={id} title={<>{title || name || 'Agent'}{running && <> <Spinner size="md" aria-label="running" /></>}</>} />
        <ModalBody style={{ overflow: 'hidden' }}>
          <div
            ref={pane}
            tabIndex={0}
            style={{ height: '65vh', overflowY: 'auto', overscrollBehavior: 'contain', textAlign: 'left' }}
            onScroll={(e) => {
              const el = e.currentTarget;
              follow.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
            }}
          >
            {!lines.length && <Content component="small">{err || (running ? 'Waiting for the agent…' : 'Nothing reported')}</Content>}
            {lines.map((l, i) => <Fragment key={i}><Line l={l} /></Fragment>)}
          </div>
        </ModalBody>
      </Modal>
    </>
  );
};
