import { useState } from 'react'
import { Form } from 'react-aria-components'
import { Page, Shell, pageData } from './layout'
import { plural, when } from './format'
import {
  AreaField, Button, Card, ConfirmButton, Dot, Drawer, Empty, Field, FormSelect, IconClose, IconPlus, Notice, Status,
} from './kit'

type Worker = {
  ID: string; Name: string; Role: string; Status: string; Channels: string; ReviewMode: string; NodeName: string
}
type BasePage = {
  Version: string; Error: string; WorkerNodes: { ID: string; Name: string }[] | null
}
type WorkersData = BasePage & { Page: 'workers'; Workers: (Worker & { ToolCount: number })[] | null }
type WorkerData = BasePage & {
  Page: 'worker_detail'; Worker: Worker & { Persona: string; NodeID: string; CreatedAt: string }
  Activity: { Summary: string; Status: string; TimeAgo: string }[] | null
  AllowedTools: string; AllowedRepos: string; MaxTokens: number; MaxCost: number; MaxIters: number
  SlackChannel: string; SlackBotToken: string; SlackAppToken: string; WebhookSecret: string
}
export type WorkerPages = WorkersData | WorkerData

const reviewModes = [
  { id: 'auto', label: 'Automatic' }, { id: 'review_first', label: 'Review first' }, { id: 'always_approve', label: 'Always approve' },
]
const reviewLabel = (mode: string) => reviewModes.find(option => option.id === mode)?.label ?? mode
const agentHref = (id: string) => '/workers/' + encodeURIComponent(id)
// Same rule as agentActive in internal/hub/dashboard_pages.go.
const active = (status: string) => status === 'active' || status === 'running' || status === 'working'

function AgentStatus({ status }: { status: string }) {
  return <Status tone={active(status) ? 'ok' : status === 'error' ? 'bad' : 'muted'}>{status || 'idle'}</Status>
}

function AgentForm({ data }: { data: WorkerPages }) {
  const edit = data.Page === 'worker_detail' ? data : undefined
  const worker = edit?.Worker
  const nodes = data.WorkerNodes ?? []
  const knownNode = nodes.some(node => node.ID === worker?.NodeID)
  const nodeOptions = [
    { id: '', label: 'Any worker' },
    ...(worker?.NodeID && !knownNode ? [{ id: worker.NodeID, label: worker.NodeName || 'Previously assigned worker' }] : []),
    ...nodes.map(node => ({ id: node.ID, label: node.Name })),
  ]
  const tokenHint = (status?: string) => status === 'saved' ? 'Saved. Leave blank to keep it' : edit ? 'Not set' : undefined
  return <Form className="c-form" method="post" action={worker ? agentHref(worker.ID) + '/edit' : '/workers'}>
    <div className="c-form-grid">
      <Field label="Name" name="name" defaultValue={worker?.Name} isRequired autoFocus={!edit} />
      <Field label="Role" name="role" defaultValue={worker?.Role} placeholder="Agent" />
      <AreaField label="Persona" name="persona" defaultValue={worker?.Persona} className="c-wide" />
      <FormSelect label="Review mode" name="review_mode" options={reviewModes} defaultValue={worker?.ReviewMode || 'auto'} />
      <FormSelect label="Runs on" name="node_id" options={nodeOptions} defaultValue={worker?.NodeID || ''} />
      <Field label="Channels" name="channels" defaultValue={worker?.Channels} placeholder="slack" className="c-wide" />
    </div>
    <Card title="Guardrails">
      <div className="c-form-grid">
        <Field label="Allowed tools" name="allowed_tools" defaultValue={edit?.AllowedTools} />
        <Field label="Allowed repositories" name="allowed_repos" defaultValue={edit?.AllowedRepos} />
        <Field label="Max tokens per turn" name="max_tokens" type="number" defaultValue={edit?.MaxTokens || undefined} placeholder="Unlimited" />
        <Field label="Daily cost limit" name="max_cost" type="number" step="0.01" defaultValue={edit?.MaxCost || undefined} placeholder="Unlimited" />
        <Field label="Max iterations" name="max_iters" type="number" defaultValue={edit?.MaxIters || undefined} placeholder="Unlimited" />
      </div>
    </Card>
    <Card title="Slack">
      <div className="c-form-grid">
        <Field label="Bot token" name="slack_bot_token" type="password" placeholder={tokenHint(edit?.SlackBotToken)} />
        <Field label="App token" name="slack_app_token" type="password" placeholder={tokenHint(edit?.SlackAppToken)} />
        <Field label="Channel" name="slack_channel" defaultValue={edit?.SlackChannel} />
      </div>
    </Card>
    <div className="c-form-actions"><Button type="submit" variant="primary">{edit ? 'Save changes' : 'Create agent'}</Button></div>
  </Form>
}

function AgentDrawer({ title, open, onClose, data }: { title: string; open: boolean; onClose: () => void; data: WorkerPages }) {
  return <Drawer open={open} onClose={onClose} label={title} width={560}>
    <div className="dr">
      <div className="dr-h">
        <h2 className="c-h1">{title}</h2>
        <span className="c-spacer" />
        <Button variant="ghost" size="sm" icon aria-label="Close" onPress={onClose}><IconClose size={15} /></Button>
      </div>
      <div className="dr-b"><AgentForm data={data} /></div>
    </div>
  </Drawer>
}

export function Workers({ initial }: { initial: WorkersData }) {
  const [data, setData] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [creating, setCreating] = useState(false)
  const [error, setError] = useState(initial.Error)
  const agents = data.Workers ?? []
  async function remove(worker: Worker) {
    setBusy(true)
    setError('')
    try {
      setData(await pageData<WorkersData>(agentHref(worker.ID), { method: 'DELETE' }))
    } catch {
      setError('Could not remove the agent.')
    } finally {
      setBusy(false)
    }
  }
  return <Shell version={data.Version} path="/workers">
    <div className="c-page">
      <header className="c-pagebar">
        <h1 className="c-h1">Agents</h1>
        <span className="c-count">{plural(agents.length, 'agent')}</span>
        <span className="c-spacer" />
        <Button variant="primary" size="sm" onPress={() => setCreating(true)}><IconPlus size={14} />New agent</Button>
      </header>
      {error && <div className="c-body"><Notice tone="bad">{error}</Notice></div>}
      {agents.length ? <div className="c-list" aria-busy={busy}>
        <div className="c-list-head ml-agents">
          <span /><span>Agent</span><span className="ml-hide">Runs on</span><span className="ml-hide">Review</span><span className="ml-act" />
        </div>
        {agents.map(worker => <div className="c-row c-row--open ml-agents" key={worker.ID}>
          <Dot color={active(worker.Status) ? 'var(--ok)' : 'var(--t4)'} title={worker.Status} />
          <div>
            <a className="c-p" href={agentHref(worker.ID)}>{worker.Name}</a>
            <div className="c-m">{[worker.Role, worker.Channels, plural(worker.ToolCount, 'tool'), worker.Status].filter(Boolean).join(' · ')}</div>
          </div>
          <span className="ml-cell ml-hide">{worker.NodeName || 'Any worker'}</span>
          <span className="ml-cell ml-hide">{reviewLabel(worker.ReviewMode)}</span>
          <span className="ml-act">
            <ConfirmButton label="Remove" title={'Remove agent ' + worker.Name + '?'} confirmLabel="Remove agent" isDisabled={busy}
              message="The agent stops answering on its channels." onConfirm={() => remove(worker)} />
          </span>
        </div>)}
      </div> : <div className="c-body">
        <Empty box>No agents yet. An agent answers in Slack and runs its work on one of your workers. Email and SMS are planned.</Empty>
      </div>}
    </div>
    <AgentDrawer title="New agent" open={creating} onClose={() => setCreating(false)} data={data} />
  </Shell>
}

export function WorkerDetail({ data }: { data: WorkerData }) {
  const worker = data.Worker
  const [editing, setEditing] = useState(false)
  const facts: [string, string][] = [
    ['Status', worker.Status || 'idle'], ['Role', worker.Role], ['Review', reviewLabel(worker.ReviewMode)],
    ['Runs on', worker.NodeName || 'Any worker'], ['Channels', worker.Channels], ['Webhook secret', data.WebhookSecret], ['Created', when(worker.CreatedAt) || worker.CreatedAt],
  ]
  return <Shell version={data.Version} path="/workers" detail>
    <Page title={worker.Name} count={<AgentStatus status={worker.Status} />}
      actions={<Button size="sm" onPress={() => setEditing(true)}>Edit agent</Button>}>
      {data.Error && <Notice tone="bad">{data.Error}</Notice>}
      <div className="dt-cols">
        <div className="ov-main">
          {worker.Persona && <Card title="Persona"><p className="dt-persona">{worker.Persona}</p></Card>}
          <section>
            <div className="ov-sec-h"><h2 className="c-h2">Recent activity</h2></div>
            {data.Activity?.length ? data.Activity.map((activity, index) => <div className="ov-row" key={activity.Summary + '/' + index}>
              <Dot color={activity.Status === 'error' ? 'var(--bad)' : 'var(--acc)'} />
              <div className="ov-row-body"><span className="c-p">{activity.Summary}</span><span className="c-m">{activity.Status}</span></div>
              <span className="ov-row-meta">{activity.TimeAgo}</span>
            </div>) : <Empty box>No activity yet.</Empty>}
          </section>
        </div>
        <aside className="ov-side">
          <Card title="Details">
            <div className="c-kv">{facts.flatMap(([name, value]) => [<span key={name}>{name}</span>, <span key={name + '-v'}>{value || '—'}</span>])}</div>
          </Card>
        </aside>
      </div>
    </Page>
    <AgentDrawer title={'Edit ' + worker.Name} open={editing} onClose={() => setEditing(false)} data={data} />
  </Shell>
}
