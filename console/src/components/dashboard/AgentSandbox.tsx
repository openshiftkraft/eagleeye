import { Button, Content } from '@patternfly/react-core';
import { HandPaperIcon, PlayIcon } from '@patternfly/react-icons';
import { useCallback, useState } from 'react';
import type { FC } from 'react';
import { fetchRunSandbox, resumeRun, usePolled } from './api';

/** What a person does about run (namespace/name)'s agent sandbox: approve the rules it proposed
 *  after denied requests (in the sandbox's dashboard: an orange button), then resume the run
 *  where it stopped. Nothing when it waits for no one. */
export const AgentSandbox: FC<{ run: string }> = ({ run }) => {
  const load = useCallback(() => fetchRunSandbox(run), [run]);
  const { data } = usePolled(load, 5000);
  const [resumed, setResumed] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string>();
  const sb = data?.sandbox;
  if (!data || !sb) return null;
  const small = { marginTop: 'var(--pf-t--global--spacer--xs)', fontSize: 'var(--pf-t--global--font--size--body--sm)' };
  if (data.pending > 0) {
    return (
      <div style={small}>
        <a href={sb.proposalsUrl} target="_blank" rel="noopener noreferrer" style={{
          color: 'var(--pf-t--global--text--color--status--warning--default)', fontWeight: 'var(--pf-t--global--font--weight--body--bold)',
        }}>
          <HandPaperIcon /> Waiting Approval
        </a>
      </div>
    );
  }
  if (!data.resumable || data.approved === 0) return null;
  if (resumed) return <div style={small}><Content component="small">resumed</Content></div>;
  const resume = () => {
    setBusy(true);
    resumeRun(run).then((r) => { setResumed(r.name); setErr(undefined); })
      .catch((e: Error) => setErr(e.message)).finally(() => setBusy(false));
  };
  return (
    <div style={small}>
      <Button variant="link" isInline icon={<PlayIcon />} onClick={resume} isDisabled={busy}>Resume</Button>
      {err && <Content component="small" style={{ display: 'block', color: 'var(--pf-t--global--text--color--status--danger--default)' }}>{err}</Content>}
    </div>
  );
};
