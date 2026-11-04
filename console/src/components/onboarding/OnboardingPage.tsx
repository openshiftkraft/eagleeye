import {
  Alert,
  Button,
  Checkbox,
  Content,
  DescriptionList,
  DescriptionListDescription,
  DescriptionListGroup,
  DescriptionListTerm,
  Form,
  FormGroup,
  FormHelperText,
  HelperText,
  HelperTextItem,
  List,
  ListItem,
  PageSection,
  Spinner,
  TextArea,
  TextInput,
  Title,
  Wizard,
  WizardStep,
} from '@patternfly/react-core';
import { DocumentTitle } from '@openshift-console/dynamic-plugin-sdk';
import { useEffect, useMemo, useState } from 'react';
import type { FC } from 'react';
import { Link } from 'react-router';

import { applyOnboarding, fetchProject, fetchTemplates, mergeParams, planOnboarding } from './api';
import type { OnboardingPlan, OnboardingResult, OnboardingTemplate } from './api';

const KIND_TITLE: Record<string, string> = { platform: 'Platform', build: 'Build', deploy: 'Deployment', promotion: 'Promotion', verify: 'Verification' };
const KINDS = ['platform', 'build', 'deploy', 'promotion', 'verify'];

const Muted: FC<{ children: React.ReactNode }> = ({ children }) => (
  <span style={{ color: 'var(--pf-t--global--text--color--subtle)' }}>{children}</span>
);

const ext = (url: string, text: string) => <a href={url} target="_blank" rel="noopener noreferrer">{text}</a>;

/** Add application: pick onboarding templates, set their parameters, review the plan, create (as you). */
export const OnboardingPage: FC = () => {
  const [templates, setTemplates] = useState<OnboardingTemplate[]>();
  const [loadError, setLoadError] = useState<string>();
  const [app, setApp] = useState('');
  const [project, setProject] = useState('');
  const [projectFacts, setProjectFacts] = useState<Record<string, string>>();
  const [projectError, setProjectError] = useState<string>();
  const [picked, setPicked] = useState<string[]>([]);
  const [values, setValues] = useState<Record<string, string>>({});
  const [plan, setPlan] = useState<OnboardingPlan>();
  const [planError, setPlanError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<OnboardingResult>();
  const [applyError, setApplyError] = useState<string>();

  useEffect(() => {
    fetchTemplates()
      .then((ts) => {
        setTemplates(ts);
        setPicked(ts.map((t) => t.name)); // all picked: unpick what does not apply
      })
      .catch((e: Error) => setLoadError(e.message));
  }, []);

  const chosen = useMemo(() => (templates || []).filter((t) => picked.includes(t.name)), [templates, picked]);
  const params = useMemo(() => mergeParams(chosen), [chosen]);
  // what the page knows: the app, its project's facts, then what the user typed; else the defaults
  const known: Record<string, string> = { APP_NAME: app, NAMESPACE_PREFIX: app ? `eagleeye-${app}` : '', ...projectFacts };
  const valueOf = (name: string, dflt?: string) => values[name] ?? known[name] ?? dflt ?? '';
  const request = () => ({
    templates: picked,
    params: Object.fromEntries(params.map((p) => [p.name, valueOf(p.name, p.value)]).filter(([, v]) => v !== '')),
  });

  const checkProject = () => {
    setProjectError(undefined);
    setProjectFacts(undefined);
    fetchProject(project)
      .then(setProjectFacts)
      .catch((e: Error) => setProjectError(e.message));
  };
  const review = () => {
    setPlan(undefined);
    setPlanError(undefined);
    setBusy(true);
    planOnboarding(request())
      .then(setPlan)
      .catch((e: Error) => setPlanError(e.message))
      .finally(() => setBusy(false));
  };
  const create = () => {
    setApplyError(undefined);
    setBusy(true);
    applyOnboarding(request())
      .then(setResult)
      .catch((e: Error) => setApplyError(e.message))
      .finally(() => setBusy(false));
  };

  const appObject = plan?.objects.find((o) => o.startsWith('App/'));
  const appKey = appObject ? `${appObject.split('/')[2]}~${appObject.split('/')[1]}` : undefined;
  const byNamespace = (plan?.objects || []).reduce<Record<string, string[]>>((acc, o) => {
    const parts = o.split('/');
    const ns = parts.length === 3 ? parts[1] : '(cluster)';
    (acc[ns] = acc[ns] || []).push(parts.length === 3 ? `${parts[0]} ${parts[2]}` : `${parts[0]} ${parts[1]}`);
    return acc;
  }, {});

  return (
    <>
      <DocumentTitle>Add application</DocumentTitle>
      <PageSection>
        <Title headingLevel="h1">Add application</Title>
      </PageSection>
      <PageSection>
        {loadError && <Alert variant="danger" isInline title={loadError} />}
        {!templates && !loadError && <Spinner size="lg" />}
        {templates && (
          <Wizard height={600} onClose={() => history.back()}>
            <WizardStep name="Application" id="app" footer={{ isNextDisabled: !app || !projectFacts }}>
              <Form>
                <FormGroup label="Name" isRequired fieldId="app">
                  <TextInput id="app" value={app} onChange={(_e, v) => setApp(v.toLowerCase())} />
                </FormGroup>
                <FormGroup label="GitLab project" isRequired fieldId="project">
                  <TextInput id="project" value={project} placeholder="group/name" onChange={(_e, v) => setProject(v)}
                    onBlur={() => project && checkProject()} />
                  <FormHelperText>
                    <HelperText>
                      {projectError && <HelperTextItem variant="error">{projectError}</HelperTextItem>}
                      {projectFacts && <HelperTextItem variant="success">{ext(projectFacts.webUrl, projectFacts.GITLAB_PROJECT)} · {projectFacts.defaultBranch}</HelperTextItem>}
                    </HelperText>
                  </FormHelperText>
                </FormGroup>
              </Form>
            </WizardStep>
            <WizardStep name="Templates" id="templates" footer={{ isNextDisabled: !picked.length }}>
              {KINDS.concat(templates.map((t) => t.kind).filter((k) => !KINDS.includes(k))).filter((k, i, a) => a.indexOf(k) === i)
                .filter((k) => templates.some((t) => t.kind === k)).map((k) => (
                  <div key={k} style={{ marginBottom: 'var(--pf-t--global--spacer--md)' }}>
                    <Title headingLevel="h3" size="md">{KIND_TITLE[k] || k}</Title>
                    {templates.filter((t) => t.kind === k).map((t) => (
                      <Checkbox key={t.name} id={`t-${t.name}`} label={t.title} description={t.description} isChecked={picked.includes(t.name)}
                        onChange={(_e, on) => setPicked(on ? [...picked, t.name] : picked.filter((n) => n !== t.name))} />
                    ))}
                  </div>
                ))}
            </WizardStep>
            <WizardStep name="Parameters" id="params" footer={{ onNext: review }}>
              <Form isHorizontal>
                {params.filter((p) => !p.generated).map((p) => {
                  const v = valueOf(p.name, p.value);
                  const long = v.includes('\n') || p.name.endsWith('_KEY');
                  return (
                    <FormGroup key={p.name} label={p.title || p.name} isRequired={p.required} fieldId={`p-${p.name}`}>
                      {long ? (
                        <TextArea id={`p-${p.name}`} value={v} rows={3} onChange={(_e, x) => setValues({ ...values, [p.name]: x })} />
                      ) : (
                        <TextInput id={`p-${p.name}`} value={v} validated={p.required && !v ? 'error' : 'default'}
                          onChange={(_e, x) => setValues({ ...values, [p.name]: x })} />
                      )}
                      {p.description && <FormHelperText><HelperText><HelperTextItem>{p.description}</HelperTextItem></HelperText></FormHelperText>}
                    </FormGroup>
                  );
                })}
              </Form>
            </WizardStep>
            <WizardStep name="Review" id="review" footer={{ nextButtonText: 'Create', onNext: create, isNextDisabled: !plan || plan.errors.length > 0 || plan.denied.length > 0 || busy }}>
              {busy && !plan && <Spinner />}
              {planError && <Alert variant="danger" isInline title={planError} />}
              {plan && (
                <>
                  {plan.errors.map((e) => <Alert key={e} variant="danger" isInline title={e} />)}
                  {plan.denied.length > 0 && (
                    <Alert variant="danger" isInline title="Not allowed for you">
                      <List>{plan.denied.map((d) => <ListItem key={d}>{d}</ListItem>)}</List>
                    </Alert>
                  )}
                  <DescriptionList isHorizontal style={{ marginTop: 'var(--pf-t--global--spacer--md)' }}>
                    <DescriptionListGroup>
                      <DescriptionListTerm>Created as you</DescriptionListTerm>
                      <DescriptionListDescription>
                        {Object.entries(byNamespace).map(([ns, objs]) => (
                          <div key={ns}><strong>{ns}</strong>: <Muted>{objs.join(', ')}</Muted></div>
                        ))}
                      </DescriptionListDescription>
                    </DescriptionListGroup>
                    <DescriptionListGroup>
                      <DescriptionListTerm>Merge request</DescriptionListTerm>
                      <DescriptionListDescription>
                        {plan.fileList.length} files: <Muted>{plan.fileList.join(', ')}</Muted>
                      </DescriptionListDescription>
                    </DescriptionListGroup>
                    <DescriptionListGroup>
                      <DescriptionListTerm>GitLab</DescriptionListTerm>
                      <DescriptionListDescription>
                        {plan.branches.length > 0 && <div>branches {plan.branches.join(', ')}</div>}
                        {plan.webhooks.length > 0 && <div>Pipelines as Code webhook</div>}
                        {plan.tokens.length > 0 && <div>project access token for {plan.tokens.map((t) => t.split(':')[0]).join(', ')}</div>}
                      </DescriptionListDescription>
                    </DescriptionListGroup>
                    {plan.platform.length > 0 && (
                      <DescriptionListGroup>
                        <DescriptionListTerm>Platform settings</DescriptionListTerm>
                        <DescriptionListDescription>{plan.platform.join(', ')}</DescriptionListDescription>
                      </DescriptionListGroup>
                    )}
                  </DescriptionList>
                </>
              )}
            </WizardStep>
            <WizardStep name="Done" id="done" footer={{ isNextDisabled: true, isBackDisabled: busy, nextButtonText: 'Finish' }}>
              {busy && <Spinner />}
              {applyError && <Alert variant="danger" isInline title={applyError} />}
              {result && (
                <Content>
                  <Title headingLevel="h3">{result.app}</Title>
                  <DescriptionList isHorizontal>
                    {result.mergeRequest && (
                      <DescriptionListGroup>
                        <DescriptionListTerm>Merge request</DescriptionListTerm>
                        <DescriptionListDescription>{ext(result.mergeRequest, result.mergeRequest)}</DescriptionListDescription>
                      </DescriptionListGroup>
                    )}
                    <DescriptionListGroup>
                      <DescriptionListTerm>Created</DescriptionListTerm>
                      <DescriptionListDescription>{result.applied.length} objects</DescriptionListDescription>
                    </DescriptionListGroup>
                    {result.branchesCreated.length > 0 && (
                      <DescriptionListGroup>
                        <DescriptionListTerm>Branches</DescriptionListTerm>
                        <DescriptionListDescription>{result.branchesCreated.join(', ')}</DescriptionListDescription>
                      </DescriptionListGroup>
                    )}
                    {appKey && (
                      <DescriptionListGroup>
                        <DescriptionListTerm>Release Dashboard</DescriptionListTerm>
                        <DescriptionListDescription>
                          <Link to={`/eagleeye/release-dashboard/${encodeURIComponent(appKey)}`}>{result.app}</Link>
                        </DescriptionListDescription>
                      </DescriptionListGroup>
                    )}
                  </DescriptionList>
                  {result.mergeRequest && <Button variant="primary" component="a" href={result.mergeRequest} target="_blank">Open the merge request</Button>}
                </Content>
              )}
            </WizardStep>
          </Wizard>
        )}
      </PageSection>
    </>
  );
};
