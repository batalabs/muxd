import { useState } from 'react'
import { createRoot } from 'react-dom/client'
import { Page, Shell, pageData } from './layout'
import { cost, money, nodeHref, plural, tokens, type SessionCard } from './format'
import { Memory, Settings, type OperationsData } from './operations'
import { Logs } from './logs'
import { Workers, WorkerDetail, type WorkerPages } from './workers'
import { NodeConfig, type NodeConfigData } from './node-config'
import { AccountSessions, type AccountSessionsData } from './account-sessions'
import { HubSessions, type HubSessionsData } from './hub-sessions'
import { SessionPage, type SessionPageData } from './session-page'
import { sessionLinks } from './session-live'
import { Nodes, NodeDetail, type NodeCard, type NodeDetailData, type NodesData } from './nodes'
import { LocalModel, type LocalModelData } from './local-model'
import { HostedModels, type HostedModelData } from './hosted-models'
import { WorkerAccess, type WorkerAccessData } from './worker-access'
import { Members, type MembersData } from './members'
import { Devices, type DevicesData } from './devices'
import { ChangePassword, type ChangePasswordData } from './change-password'
import { Card, Dot, Empty, IconArrowRight, Notice, RefreshButton, StatStrip } from './kit'

type DashboardData = {
  Page: 'dashboard'
  Version: string
  Stats: { Nodes: number; NodesOnline: number; Workers: number; WorkersActive: number; Sessions: number; Cost: number; Tokens: number }
  Nodes: NodeCard[] | null
  RecentSessions: SessionCard[] | null
  CostByModel: { Model: string; Cost: number }[] | null
}
type PageData = { Page: 'login'; Error: string } | NodeDetailData | DashboardData | HubSessionsData | SessionPageData | NodesData | OperationsData | WorkerPages | NodeConfigData | AccountSessionsData | LocalModelData | HostedModelData
  | WorkerAccessData | MembersData | DevicesData | ChangePasswordData


function Login({ error }: { error: string }) {
  return <main className="si">
    <div className="si-card">
      <div className="si-brand"><img src="/static/favicon-32x32.png" width={22} height={22} alt="" />muxd</div>
      <div>
        <h1 className="c-h1">Open the built-in Hub dashboard</h1>
        <p className="c-sub si-intro">Run <code>muxd dashboard</code> on this computer to open this page signed in.</p>
      </div>
      {error && <Notice tone="bad">{error}</Notice>}
    </div>
  </main>
}

// The dot follows the session lists: green while the worker is online, grey when not.
function SessionRow({ session, online }: { session: SessionCard; online: boolean }) {
  return <div className="ov-row">
    <Dot color={online ? 'var(--ok)' : 'var(--t4)'} title={online ? 'Worker online' : 'Worker offline'} />
    <div className="ov-row-body">
      {session.ID ? <a className="c-p" href={sessionLinks({ worker_id: session.NodeID, id: session.ID }, true).page}>{session.Title || 'Untitled session'}</a>
        : <span className="c-p">{session.Title || 'Untitled session'}</span>}
      <span className="c-m"><a href={nodeHref(session.NodeID)}>{session.NodeName}</a> · {session.Provider}/{session.Model}</span>
    </div>
    <span className="ov-row-meta">{session.TimeAgo}</span>
  </div>
}

function Dashboard({ initial }: { initial: DashboardData }) {
  const [data, setData] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const { Stats: stats, RecentSessions: sessions, Nodes: nodes, CostByModel: costs } = data

  async function refresh() {
    setBusy(true)
    setError('')
    try {
      setData(await pageData<DashboardData>('/'))
    } catch {
      setError('Could not refresh the dashboard.')
    } finally {
      setBusy(false)
    }
  }

  return <Shell version={data.Version} path="/">
    <Page title="Dashboard" count={plural(stats.NodesOnline, 'worker') + ' online'} className="ov"
      actions={<RefreshButton label="Refresh dashboard" busy={busy} onPress={refresh} />}>
      {error && <Notice tone="bad">{error}</Notice>}
      <StatStrip items={[
        { value: `${stats.NodesOnline} / ${stats.Nodes}`, label: 'Workers online' },
        { value: `${stats.WorkersActive} / ${stats.Workers}`, label: 'Agents active' },
        { value: stats.Sessions, label: 'Sessions' },
        { value: money(stats.Cost), sub: tokens(stats.Tokens), label: 'Cost' },
      ]} />
      <div className="ov-cols">
        <div className="ov-main">
          <section>
            <div className="ov-sec-h">
              <h2 className="c-h2">Recent sessions</h2>
              <span className="c-spacer" />
              {sessions?.length ? <a className="c-link ov-more" href="/sessions">View all <IconArrowRight size={12} /></a> : null}
            </div>
            {sessions?.length ? <div className="ov-list">{sessions.map(session => <SessionRow key={session.NodeID + '/' + session.ID} session={session}
              online={nodes?.some(node => node.ID === session.NodeID && node.Status === 'online') ?? false} />)}</div> :
              <Empty box>No sessions yet. Run <code>muxd</code> in a project folder to start one.</Empty>}
          </section>
        </div>
        <aside className="ov-side">
          <Card title="Workers">
            {nodes?.length ? nodes.map(node => <a key={node.ID} className="ov-node" href={nodeHref(node.ID)}>
              <Dot color={node.Status === 'online' ? 'var(--ok)' : 'var(--t4)'} />
              <span className="ov-row-body">
                <span className="c-p">{node.Name}</span>
                <span className="c-m">{[node.Model, [node.Platform, node.Arch].filter(Boolean).join('/')].filter(Boolean).join(' · ')}</span>
              </span>
            </a>) : <Empty>No workers connected.</Empty>}
          </Card>
          {costs?.length ? <Card title="Cost by model">
            {costs.map(entry => <div className="c-li" key={entry.Model}><span className="wrap">{entry.Model}</span><b>{cost(entry.Cost)}</b></div>)}
          </Card> : null}
        </aside>
      </div>
    </Page>
  </Shell>
}

const root = document.getElementById('hub-react')
if (root?.dataset.page) {
  const page: PageData = JSON.parse(root.dataset.page)
  delete root.dataset.page
  let screen
  switch (page.Page) {
    case 'login': screen = <Login error={page.Error} />; break
    case 'account_sessions': screen = <AccountSessions data={page} />; break
    case 'dashboard': screen = <Dashboard initial={page} />; break
    case 'sessions': screen = <HubSessions initial={page} />; break
    case 'session': screen = <SessionPage data={page} />; break
    case 'nodes': screen = <Nodes initial={page} />; break
    case 'node_detail': screen = <NodeDetail initial={page} />; break
    case 'node_config': screen = <NodeConfig data={page} />; break
    case 'logs': screen = <Logs initial={page} />; break
    case 'memory': screen = <Memory initial={page} />; break
    case 'settings': screen = <Settings version={page.Version} network={page.Network} />; break
    case 'workers': screen = <Workers initial={page} />; break
    case 'worker_detail': screen = <WorkerDetail data={page} />; break
    case 'local_models': screen = <LocalModel data={page} />; break
    case 'hosted_models': screen = <HostedModels data={page} />; break
    case 'worker_access': screen = <WorkerAccess data={page} />; break
    case 'members': screen = <Members data={page} />; break
    case 'devices': screen = <Devices data={page} />; break
    case 'change_password': screen = <ChangePassword data={page} />; break
  }
  createRoot(root).render(screen)
}
