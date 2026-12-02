import { useMemo, useState } from 'react'
import { Sheet, Shell } from './layout'
import { plural } from './format'
import { Button, Empty, IconPlus, Notice, PageBar } from './kit'
import { NewSessionForm, type Model, type SessionRow, type Worker } from './session-detail'
import { SessionBrowser } from './session-list'

export type AccountSessionsData = {
  Page: 'account_sessions'
  Version: string
  WorkerID: string
  Origin: string
  Created: string
  Workers: Worker[]
  Models: Record<string, Model[] | null> | null
  Sessions: SessionRow[] | null
}

export function AccountSessions({ data }: { data: AccountSessionsData }) {
  const rows = useMemo(() => data.Sessions ?? [], [data.Sessions])
  // Deleted sessions leave the count, and the notice about a session that is gone goes too.
  const [deleted, setDeleted] = useState<ReadonlySet<string>>(new Set())
  const count = rows.filter(r => !deleted.has(r.id)).length
  const created = data.Created && !deleted.has(data.Created) ? data.Created : ''
  const [creating, setCreating] = useState(false)
  const onlineCount = data.Workers.filter(w => w.Online).length
  return <Shell version={data.Version} path="/access/sessions">
    <div className="c-page ss-page">
      <PageBar title="Your sessions" count={plural(count, 'session')}>
        {data.Workers.length > 0 && <Button variant="primary" size="sm" onPress={() => setCreating(true)}><IconPlus size={14} /> New session</Button>}
      </PageBar>
      {created && <div className="ss-notice"><Notice tone="ok">Session created. Run <code>/resume {created}</code> in a terminal connected to this Hub.</Notice></div>}
      {!data.Workers.length ? <div className="c-body"><Empty box>No workers have been assigned to you yet. Ask the Hub owner or an admin for access to a worker.</Empty></div>
        : <SessionBrowser rows={rows} workers={data.Workers} admin={false} onDeleted={row => setDeleted(prev => new Set(prev).add(row.id))}
          empty={onlineCount ? 'No sessions yet. Start one with New session.' : 'No sessions yet.'}
          toolbar={<><span className="c-spacer" /><span className="c-sub ss-hint">Connect a terminal with <code>muxd setup {data.Origin}</code></span></>} />}
    </div>
    <Sheet open={creating} onClose={() => setCreating(false)} title="New session">
      <NewSessionForm workers={data.Workers} models={data.Models ?? {}} initialWorker={data.WorkerID} />
    </Sheet>
  </Shell>
}
