/**
 * Interactive JSON tree viewer with per-node expand/collapse and global expand/collapse all.
 *
 * Used to render raw in-toto statement payloads, sigstore bundle contents, and
 * dependency signature reports. Starts fully expanded so users see all data
 * immediately, with the ability to collapse subtrees for navigation.
 *
 * Renders syntax-highlighted JSON with clickable object/array nodes that show
 * a summary (key count / item count) when collapsed.
 */
import React, { useState, useCallback } from 'react';
import { Button, Split, SplitItem } from '@patternfly/react-core';

interface JsonTreeViewProps {
  data: unknown;
  defaultExpanded?: boolean;
}

interface NodeProps {
  keyName?: string;
  value: unknown;
  depth: number;
  expandAll: boolean | null;
  expandGeneration: number;
  isLast: boolean;
}

function JsonNode({ keyName, value, depth, expandAll, expandGeneration, isLast }: NodeProps) {
  const [localExpanded, setLocalExpanded] = useState(true);
  const [lastGeneration, setLastGeneration] = useState(expandGeneration);

  let expanded = localExpanded;
  if (expandGeneration !== lastGeneration && expandAll !== null) {
    expanded = expandAll;
    if (expanded !== localExpanded) {
      setLocalExpanded(expandAll);
      setLastGeneration(expandGeneration);
    }
  }

  const indent = depth * 20;
  const comma = isLast ? '' : ',';

  if (value === null) {
    return (
      <div style={{ paddingLeft: indent }} className="json-line">
        {keyName !== undefined && <span className="json-key">"{keyName}"</span>}
        {keyName !== undefined && <span className="json-punct">: </span>}
        <span className="json-null">null</span>
        <span className="json-punct">{comma}</span>
      </div>
    );
  }

  if (typeof value === 'boolean') {
    return (
      <div style={{ paddingLeft: indent }} className="json-line">
        {keyName !== undefined && <span className="json-key">"{keyName}"</span>}
        {keyName !== undefined && <span className="json-punct">: </span>}
        <span className="json-bool">{String(value)}</span>
        <span className="json-punct">{comma}</span>
      </div>
    );
  }

  if (typeof value === 'number') {
    return (
      <div style={{ paddingLeft: indent }} className="json-line">
        {keyName !== undefined && <span className="json-key">"{keyName}"</span>}
        {keyName !== undefined && <span className="json-punct">: </span>}
        <span className="json-number">{String(value)}</span>
        <span className="json-punct">{comma}</span>
      </div>
    );
  }

  if (typeof value === 'string') {
    const displayVal = value.length > 120 ? value.slice(0, 120) + '...' : value;
    return (
      <div style={{ paddingLeft: indent }} className="json-line">
        {keyName !== undefined && <span className="json-key">"{keyName}"</span>}
        {keyName !== undefined && <span className="json-punct">: </span>}
        <span className="json-string">"{displayVal}"</span>
        <span className="json-punct">{comma}</span>
      </div>
    );
  }

  if (Array.isArray(value)) {
    if (value.length === 0) {
      return (
        <div style={{ paddingLeft: indent }} className="json-line">
          {keyName !== undefined && <span className="json-key">"{keyName}"</span>}
          {keyName !== undefined && <span className="json-punct">: </span>}
          <span className="json-punct">[]</span>
          <span className="json-punct">{comma}</span>
        </div>
      );
    }

    return (
      <div>
        <div
          style={{ paddingLeft: indent, cursor: 'pointer' }}
          className="json-line json-expandable"
          onClick={() => setLocalExpanded(!expanded)}
        >
          <span className="json-toggle">{expanded ? '▾' : '▸'} </span>
          {keyName !== undefined && <span className="json-key">"{keyName}"</span>}
          {keyName !== undefined && <span className="json-punct">: </span>}
          {expanded ? (
            <span className="json-punct">[</span>
          ) : (
            <>
              <span className="json-punct">[</span>
              <span className="json-collapsed"> {value.length} {value.length === 1 ? 'item' : 'items'} </span>
              <span className="json-punct">]</span>
              <span className="json-punct">{comma}</span>
            </>
          )}
        </div>
        {expanded && (
          <>
            {value.map((item, i) => (
              <JsonNode
                key={i}
                value={item}
                depth={depth + 1}
                expandAll={expandAll}
                expandGeneration={expandGeneration}
                isLast={i === value.length - 1}
              />
            ))}
            <div style={{ paddingLeft: indent }} className="json-line">
              <span className="json-punct">]</span>
              <span className="json-punct">{comma}</span>
            </div>
          </>
        )}
      </div>
    );
  }

  if (typeof value === 'object') {
    const entries = Object.entries(value as Record<string, unknown>);
    if (entries.length === 0) {
      return (
        <div style={{ paddingLeft: indent }} className="json-line">
          {keyName !== undefined && <span className="json-key">"{keyName}"</span>}
          {keyName !== undefined && <span className="json-punct">: </span>}
          <span className="json-punct">{'{}'}</span>
          <span className="json-punct">{comma}</span>
        </div>
      );
    }

    return (
      <div>
        <div
          style={{ paddingLeft: indent, cursor: 'pointer' }}
          className="json-line json-expandable"
          onClick={() => setLocalExpanded(!expanded)}
        >
          <span className="json-toggle">{expanded ? '▾' : '▸'} </span>
          {keyName !== undefined && <span className="json-key">"{keyName}"</span>}
          {keyName !== undefined && <span className="json-punct">: </span>}
          {expanded ? (
            <span className="json-punct">{'{'}</span>
          ) : (
            <>
              <span className="json-punct">{'{'}</span>
              <span className="json-collapsed"> {entries.length} {entries.length === 1 ? 'key' : 'keys'} </span>
              <span className="json-punct">{'}'}</span>
              <span className="json-punct">{comma}</span>
            </>
          )}
        </div>
        {expanded && (
          <>
            {entries.map(([k, v], i) => (
              <JsonNode
                key={k}
                keyName={k}
                value={v}
                depth={depth + 1}
                expandAll={expandAll}
                expandGeneration={expandGeneration}
                isLast={i === entries.length - 1}
              />
            ))}
            <div style={{ paddingLeft: indent }} className="json-line">
              <span className="json-punct">{'}'}</span>
              <span className="json-punct">{comma}</span>
            </div>
          </>
        )}
      </div>
    );
  }

  return null;
}

export const JsonTreeView: React.FC<JsonTreeViewProps> = ({ data, defaultExpanded = true }) => {
  const [expandAll, setExpandAll] = useState<boolean | null>(null);
  const [generation, setGeneration] = useState(0);

  const handleExpandAll = useCallback(() => {
    setExpandAll(true);
    setGeneration((g) => g + 1);
  }, []);

  const handleCollapseAll = useCallback(() => {
    setExpandAll(false);
    setGeneration((g) => g + 1);
  }, []);

  return (
    <div className="json-tree">
      <style>{`
        .json-tree {
          font-family: var(--pf-t--global--font--family--mono, 'Red Hat Mono', monospace);
          font-size: 0.85rem;
          line-height: 1.6;
          overflow-x: auto;
          background: var(--pf-t--global--background--color--secondary--default);
          border-radius: 6px;
          padding: 12px;
        }
        .json-line {
          white-space: nowrap;
          padding: 1px 0;
        }
        .json-line:hover {
          background: rgba(128,128,128,0.12);
        }
        .json-expandable {
          user-select: none;
        }
        .json-toggle {
          display: inline-block;
          width: 1em;
        }
        .json-key { color: var(--pf-t--global--color--brand--default); }
        .json-string { color: var(--pf-t--global--text--color--status--danger--default); }
        .json-number { color: var(--pf-t--global--text--color--status--success--default); }
        .json-bool { color: var(--pf-t--global--color--brand--default); }
        .json-null { color: var(--pf-t--global--text--color--subtle); font-style: italic; }
        .json-punct { color: var(--pf-t--global--text--color--regular); }
        .json-toggle { color: var(--pf-t--global--text--color--regular); }
        .json-collapsed { color: var(--pf-t--global--text--color--subtle); font-style: italic; font-size: 0.8em; }
      `}</style>
      <Split hasGutter style={{ marginBottom: '8px' }}>
        <SplitItem>
          <Button variant="link" size="sm" onClick={handleExpandAll} style={{ padding: 0 }}>
            Expand all
          </Button>
        </SplitItem>
        <SplitItem>
          <Button variant="link" size="sm" onClick={handleCollapseAll} style={{ padding: 0 }}>
            Collapse all
          </Button>
        </SplitItem>
      </Split>
      <JsonNode
        value={data}
        depth={0}
        expandAll={expandAll}
        expandGeneration={generation}
        isLast={true}
      />
    </div>
  );
};
