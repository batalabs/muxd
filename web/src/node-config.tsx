import { Form } from 'react-aria-components'
import { Page, Shell } from './layout'
import { nodeHref } from './format'
import { Button, Card, Field, Notice } from './kit'

export type NodeConfigData = {
  Page: 'node_config'; Version: string; Error: string; NodeID: string; NodeName: string; Saved: boolean
  Values: Record<string, string>; Configured: Record<string, boolean>
}
const groups: [string, [string, string][]][] = [
  ['Model', [['model', 'Model']]],
  ['Networking', [['daemon_bind_address', 'Bind address'], ['ollama_url', 'Ollama URL']]],
]
const keys = [
  ['zai_api_key', 'Z.ai API key'], ['fireworks_api_key', 'Fireworks API key'], ['anthropic_api_key', 'Anthropic API key'],
  ['openai_api_key', 'OpenAI API key'], ['google_api_key', 'Google API key'], ['grok_api_key', 'xAI API key'],
  ['mistral_api_key', 'Mistral API key'], ['deepinfra_api_key', 'DeepInfra API key'],
  ['brave_api_key', 'Brave API key'], ['textbelt_api_key', 'Textbelt API key'],
]

export function NodeConfig({ data }: { data: NodeConfigData }) {
  const path = nodeHref(data.NodeID)
  return <Shell version={data.Version} path="/nodes" detail>
    <Page title={data.NodeName ? data.NodeName + ' settings' : 'Worker settings'} className="st-body"
      actions={<a className="c-btn c-btn--sm c-btn--ghost" href={data.NodeID ? path : '/nodes'}>Back to worker</a>}>
      {data.Error && <Notice tone="bad">{data.Error}</Notice>}
      {data.Saved && <Notice tone="ok">Configuration saved.</Notice>}
      {!data.Error && data.NodeID && <Form className="c-form" method="post" action={path + '/config'}>
        {groups.map(([group, entries]) => <Card key={group} title={group}>
          <div className="c-form-grid">
            {entries.map(([name, label]) => <Field key={name} label={label} name={name} defaultValue={data.Values[name]} />)}
          </div>
        </Card>)}
        <Card title="Credentials">
          <p className="st-p">Keys are stored on the worker. Leave a field empty to keep its saved value.</p>
          <div className="c-form-grid">
            {keys.map(([name, label]) => <Field key={name} label={label} name={name} type="password"
              placeholder={data.Configured[name] ? 'Saved' : undefined} />)}
          </div>
        </Card>
        <div className="c-form-actions"><Button type="submit" variant="primary">Save configuration</Button></div>
      </Form>}
    </Page>
  </Shell>
}
