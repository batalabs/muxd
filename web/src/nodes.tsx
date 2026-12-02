import { Fragment, useState } from 'react'
import { Form } from 'react-aria-components'
import { Page, Shell, pageData } from './layout'
import { ago, cost, nodeHref, plural, tokens, when, type SessionCard } from './format'
import { sessionLinks } from './session-live'
import { Button, Card, ConfirmButton, Dot, Empty, Field, IconArrowLeft, Notice, RefreshButton, Status } from './kit'
import { CoresCard, DisksCard, GPUCards, MachineFacts, MachineStats, ProcessTable, useSystem } from './machine'

export type NodeCard = {
  ID: string; Name: string; Status: string; Platform: string; Arch: string
  Version: string; Provider: string; Model: string; Tools: number; MCP: number
}
export type NodesData = { Page: 'nodes'; Version: string; Nodes: NodeCard[] | null }
export type NodeDetailData = {
  Page: 'node_detail'; Version: string; Node: NodeCard & { LastSeen: string }; Sessions: SessionCard[] | null
  Configurable: boolean
}

const platform = (node: NodeCard) => [node.Platform, node.Arch].filter(Boolean).join('/')
const online = (node: NodeCard) => node.Status === 'online'

export function Nodes({ initial }: { initial: NodesData }) {
  const [data, setData] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const nodes = data.Nodes ?? []
  async function refresh(node?: NodeCard) {
    setBusy(true)
    setError('')
    try {
      if (node) {
        const response = await fetch(nodeHref(node.ID), { method: 'DELETE' })
        if (!response.ok) throw new Error('Delete failed')
      }
      setData(await pageData<NodesData>('/nodes'))
    } catch {
      setError(node ? 'Could not remove the worker.' : 'Could not load workers.')
    } finally {
      setBusy(false)
    }
  }
  const body = document.body.dataset
  return <Shell version={data.Version} path="/nodes">
    <div className="c-page">
      <header className="c-pagebar">
        <h1 className="c-h1">Workers</h1>
        <span className="c-count">{nodes.filter(online).length} online · {nodes.length} total</span>
        <span className="c-spacer" />
        <RefreshButton label="Refresh workers" busy={busy} onPress={() => refresh()} />
      </header>
      {error && <div className="c-body"><Notice tone="bad">{error}</Notice></div>}
      {nodes.length ? <div className="c-list" aria-busy={busy}>
        <div className="c-list-head ml-workers">
          <span /><span>Worker</span><span className="ml-hide">Model</span><span className="ml-num ml-hide">Tools</span><span className="ml-act" />
        </div>
        {nodes.map(node => <div key={node.ID} className="c-row c-row--open ml-workers">
          <Dot color={online(node) ? 'var(--ok)' : 'var(--t4)'} title={node.Status} />
          <div>
            <a className="c-p" href={nodeHref(node.ID)}>{node.Name}</a>
            <div className="c-m">{[platform(node), node.Version, online(node) ? 'online' : node.Status].filter(Boolean).join(' · ')}</div>
          </div>
          <span className="ml-cell ml-hide">{[node.Provider, node.Model].filter(Boolean).join('/') || '—'}</span>
          <span className="ml-num ml-hide">{node.Tools + node.MCP}</span>
          <span className="ml-act">
            <ConfirmButton label="Remove" title={'Remove ' + node.Name + '?'} confirmLabel="Remove worker" isDisabled={busy}
              message="It reappears if it is still connected." onConfirm={() => refresh(node)} />
          </span>
        </div>)}
      </div> : <div className="c-body">
        <Empty box>No workers connected.
          {body.accountMode === 'true' && <> <a className="c-link--acc" href="/access/workers">Pair a worker</a> to get started.</>}
          {body.localMode === 'true' && <> <a className="c-link--acc" href="/local/models">Choose a model</a> to start the built-in worker.</>}
        </Empty>
      </div>}
    </div>
  </Shell>
}

export function NodeDetail({ initial }: { initial: NodeDetailData }) {
  const [data, setData] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const node = data.Node
  const path = nodeHref(node.ID)
  async function rename(form: HTMLFormElement) {
    const name = String(new FormData(form).get('name') ?? '').trim()
    if (!name || name === node.Name) return
    setBusy(true)
    setError('')
    try {
      const response = await fetch(path + '/rename', {
        method: 'POST', headers: { Accept: 'application/json' }, body: new URLSearchParams({ name }),
      })
      if (response.redirected) { window.location.assign('/login'); return }
      if (!response.ok) throw new Error('Rename failed')
      setData(await pageData<NodeDetailData>(path))
    } catch {
      setError('Could not rename the worker.')
    } finally {
      setBusy(false)
    }
  }
  const facts: [string, string | number][] = [
    ['Status', node.Status], ['Platform', platform(node)], ['Version', node.Version],
    ['Model', [node.Provider, node.Model].filter(Boolean).join('/')], ['Tools', node.Tools], ['MCP tools', node.MCP],
    ['Last seen', node.LastSeen ? when(node.LastSeen) + ' · ' + ago(node.LastSeen) : ''], ['ID', node.ID],
  ]
  const { report, error: systemError, history } = useSystem(node.ID, online(node))
  const running = new Set(report?.running_sessions ?? [])
  const sessions = data.Sessions ?? []
  const listed = new Set(sessions.map(session => session.ID))
  // A session started after the page loaded is running but not in the list yet.
  const runningRows: SessionCard[] = [
    ...sessions.filter(session => running.has(session.ID)),
    ...[...running].filter(id => !listed.has(id)).map(id => ({
      ID: id, Title: 'Session ' + id.slice(0, 8), NodeID: node.ID, NodeName: node.Name, Provider: '', Model: '',
      Cost: 0, Tokens: 0, TimeAgo: '', Messages: -1,
    })),
  ]
  const recentRows = sessions.filter(session => !running.has(session.ID))
  async function remove() {
    setBusy(true)
    setError('')
    try {
      const response = await fetch(path, { method: 'DELETE' })
      if (!response.ok) throw new Error('Delete failed')
      window.location.assign('/nodes')
    } catch {
      setError('Could not remove the worker.')
      setBusy(false)
    }
  }
  return <Shell version={data.Version} path="/nodes" detail>
    <Page title={node.Name} count={<Status tone={online(node) ? 'ok' : 'muted'}>{node.Status}</Status>}
      actions={<>
        <a className="c-link sp-back" href="/nodes"><IconArrowLeft size={12} /> Workers</a>
        {data.Configurable && <a className="c-btn c-btn--sm" href={path + '/config'}>Configure</a>}
        <ConfirmButton label="Remove" title={'Remove ' + node.Name + '?'} confirmLabel="Remove worker" isDisabled={busy}
          message="It reappears if it is still connected." onConfirm={() => void remove()} />
      </>}>
      {error && <Notice tone="bad">{error}</Notice>}
      {report && systemError && <Notice tone="bad">Live figures paused: {systemError}</Notice>}
      {report ? <MachineStats report={report} history={history} /> :
        <div className="mc-wait"><Empty box>{systemError || (online(node) ? 'Reading this worker\'s machine…' : 'This worker is offline.')}</Empty></div>}
      <div className="dt-cols mc-cols">
        <div className="mc-main">
          {report && <>
            <CoresCard report={report} />
            <GPUCards report={report} />
            <DisksCard report={report} />
            <ProcessTable report={report} />
          </>}
          <section>
            <div className="ov-sec-h">
              <h2 className="c-h2">Sessions</h2>
              <span className="c-count c-sub">{runningRows.length ? runningRows.length + ' running · ' : ''}{plural(sessions.length, 'session')}</span>
            </div>
            {runningRows.length > 0 && <>
              <h3 className="mc-h3">Running now</h3>
              <div className="ov-list">{runningRows.map(session => <SessionLine key={session.ID} session={session} running />)}</div>
            </>}
            {runningRows.length > 0 && recentRows.length > 0 && <h3 className="mc-h3">Recent</h3>}
            {recentRows.length ? <div className="ov-list">{recentRows.map((session, index) => <SessionLine key={session.ID || index} session={session} />)}</div> :
              !runningRows.length && <Empty box>{online(node) ? 'No sessions on this worker yet.'
                : <>This worker's sessions show here when it is back online. Sessions started from the Hub are also under <a className="c-link--acc" href="/sessions">Sessions</a>.</>}</Empty>}
          </section>
        </div>
        <aside className="ov-side">
          <MachineFacts report={report} />
          <Card title="Details">
            <div className="c-kv">{facts.map(([name, value]) => <Fragment key={name}><span>{name}</span><span>{value || (typeof value === 'number' ? 0 : '—')}</span></Fragment>)}</div>
          </Card>
          <Card title="Rename">
            <Form className="c-form" onSubmit={event => { event.preventDefault(); void rename(event.currentTarget) }}>
              <Field label="Worker name" name="name" defaultValue={node.Name} isRequired />
              <div className="c-form-actions"><Button type="submit" size="sm" isDisabled={busy}>Rename</Button></div>
            </Form>
          </Card>
        </aside>
      </div>
    </Page>
  </Shell>
}

function SessionLine({ session, running }: { session: SessionCard; running?: boolean }) {
  const title = session.Title || 'Untitled session'
  return <div className="ov-row">
    <Dot color={running ? 'var(--ok)' : 'var(--t4)'} title={running ? 'Running' : 'Not running'} />
    <div className="ov-row-body">
      {session.ID && session.NodeID ? <a className="c-p" href={sessionLinks({ worker_id: session.NodeID, id: session.ID }, true).page}>{title}</a>
        : <span className="c-p">{title}</span>}
      <span className="c-m">{session.Messages < 0 ? 'Started after this page opened' :
        `${plural(session.Messages, 'message')} · ${tokens(session.Tokens)} · ${cost(session.Cost)}`}</span>
    </div>
    <span className="ov-row-meta">{running ? <Status tone="ok">Running</Status> : session.TimeAgo}</span>
  </div>
}
