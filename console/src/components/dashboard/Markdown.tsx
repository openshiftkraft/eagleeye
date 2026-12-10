import type { FC } from 'react';
import { CodeBlock, CodeBlockCode, Content } from '@patternfly/react-core';
import { Table, Tbody, Td, Th, Thead, Tr } from '@patternfly/react-table';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';

/** A document written in Markdown (a backport brief...), in the console's own styles: headings,
 *  lists and text as PatternFly content, tables as compact PatternFly tables, code as code blocks.
 *  Raw HTML in the document is not rendered. */
export const Markdown: FC<{ text: string }> = ({ text }) => (
  <Content>
    <ReactMarkdown
      remarkPlugins={[remarkGfm]}
      components={{
        table: ({ children }) => <Table variant="compact" borders gridBreakPoint="">{children}</Table>,
        thead: ({ children }) => <Thead>{children}</Thead>,
        tbody: ({ children }) => <Tbody>{children}</Tbody>,
        tr: ({ children }) => <Tr>{children}</Tr>,
        th: ({ children }) => <Th>{children}</Th>,
        td: ({ children }) => <Td>{children}</Td>,
        // a fenced block: a code block; inline code stays in the text
        pre: ({ children }) => (
          <CodeBlock><CodeBlockCode>{children}</CodeBlockCode></CodeBlock>
        ),
        code: ({ children, className }) => (className ? <>{children}</> : <code>{children}</code>),
        a: ({ href, children }) => <a href={href} target="_blank" rel="noopener noreferrer">{children}</a>,
      }}
    >
      {text}
    </ReactMarkdown>
  </Content>
);
