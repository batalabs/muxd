import { useState } from 'react'
import { Form } from 'react-aria-components'
import { Page, Shell, pageData } from './layout'
import { plural } from './format'
import { Button, Card, ConfirmButton, Empty, Field, Notice } from './kit'
import type { LogsData } from './logs'
import { NetworkSettings, type NetworkData } from './network-settings'

type MemoryData = { Page: 'memory'; Version: string; Facts: { Key: string; Value: string }[] | null; FactCount: number }
export type OperationsData = LogsData | MemoryData | { Page: 'settings'; Version: string; Network?: NetworkData | null }

export function Memory({ initial }: { initial: MemoryData }) {
  const [data, setData] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function update(fields: URLSearchParams, method: 'POST' | 'DELETE') {
    setBusy(true)
    setError('')
    try {
      const url = '/memory' + (method === 'DELETE' ? '?' + fields : '')
      setData(await pageData<MemoryData>(url, { method, body: method === 'POST' ? fields : undefined }))
      return true
    } catch {
      setError('Could not update the memory fact.')
      return false
    } finally {
      setBusy(false)
    }
  }

  return <Shell version={data.Version} path="/memory">
    <div className="c-page">
      <header className="c-pagebar">
        <h1 className="c-h1">Memory</h1>
        <span className="c-count">{plural(data.FactCount, 'fact')} shared with every worker</span>
      </header>
      <div className="c-toolbar">
        <Form className="st-row st-grow" onSubmit={async event => {
          event.preventDefault()
          const form = event.currentTarget
          const fields = new FormData(form)
          if (await update(new URLSearchParams({ key: String(fields.get('key')), value: String(fields.get('value')) }), 'POST')) form.reset()
        }}>
          <Field label="Key" name="key" isRequired placeholder="deploy_branch" />
          <Field label="Value" name="value" isRequired placeholder="main" className="st-grow" />
          <Button type="submit" variant="primary" isDisabled={busy}>Add fact</Button>
        </Form>
      </div>
      {error && <div className="c-body"><Notice tone="bad">{error}</Notice></div>}
      {data.Facts?.length ? <div className="c-list" aria-busy={busy}>
        {data.Facts.map(fact => <div className="c-row mm-grid" key={fact.Key}>
          <span className="mm-key">{fact.Key}</span>
          <span className="c-r wrap">{fact.Value}</span>
          <span className="ml-act">
            <ConfirmButton label="Delete" title={'Delete ' + fact.Key + '?'} confirmLabel="Delete fact" isDisabled={busy}
              message="Connected workers stop seeing this fact." onConfirm={() => update(new URLSearchParams({ key: fact.Key }), 'DELETE')} />
          </span>
        </div>)}
      </div> : <div className="c-body"><Empty box>No shared facts yet. Facts you add here reach every connected worker.</Empty></div>}
    </div>
  </Shell>
}

export function Settings({ version, network }: { version: string; network?: NetworkData | null }) {
  return <Shell version={version} path="/settings">
    <Page title="Settings" className="st-body">
      {network && <NetworkSettings data={network} />}
      <Card title="Agent channels">
        <p className="st-p">Slack credentials and channels are set on each agent. Email and SMS channels are planned.</p>
        <a className="c-btn c-btn--sm" href="/workers">Open agents</a>
      </Card>
      <Card title="About">
        <div className="c-kv"><span>Version</span><span>{version}</span><span>Address</span><span>{window.location.host}</span></div>
      </Card>
    </Page>
  </Shell>
}
