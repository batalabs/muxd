import { useMemo, useState } from 'react'
import { Shell, pageData } from './layout'
import { compact, cost, plural } from './format'
import { Notice, PageBar, RefreshButton } from './kit'
import { type SessionRow, type Worker } from './session-detail'
import { SessionBrowser } from './session-list'

/** Sums over the sessions with counts; Uncounted is how many rows (offline workers) have none. */
type Totals = { Cost: number; Tokens: number; Uncounted: number }

export type HubSessionsData = {
  Page: 'sessions'; Version: string; Workers: Worker[] | null; Sessions: SessionRow[] | null; Totals?: Totals
}

/** The header count: sessions, cost and tokens, saying when offline rows are left out of the sums. */
function headerCount(rows: number, totals: Totals) {
  const sums = `${cost(totals.Cost)} · ${compact(totals.Tokens)} tokens`
  const partial = totals.Uncounted > 0 ? ` (partial: ${plural(totals.Uncounted, 'offline session')} not counted)` : ''
  return `${plural(rows, 'session')} · ${sums}${partial}`
}

/** The Hub's Sessions page, for the owner and admins: every session the online workers report, and the recorded sessions of offline workers. */
export function HubSessions({ initial }: { initial: HubSessionsData }) {
  const [data, setData] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const rows = useMemo(() => data.Sessions ?? [], [data.Sessions])
  const totals = data.Totals ?? { Cost: 0, Tokens: 0, Uncounted: 0 }

  async function refresh() {
    setBusy(true)
    setError('')
    try {
      setData(await pageData<HubSessionsData>('/sessions'))
    } catch {
      setError('Could not load sessions.')
    } finally {
      setBusy(false)
    }
  }

  // A deleted session leaves the header count and sums at once.
  function removed(row: SessionRow) {
    setData(prev => {
      const t = prev.Totals ?? { Cost: 0, Tokens: 0, Uncounted: 0 }
      return {
        ...prev,
        Sessions: (prev.Sessions ?? []).filter(r => r.id !== row.id || r.worker_id !== row.worker_id),
        Totals: row.stats
          ? { ...t, Cost: Math.max(0, t.Cost - row.cost), Tokens: Math.max(0, t.Tokens - row.input_tokens - row.output_tokens) }
          : { ...t, Uncounted: Math.max(0, t.Uncounted - 1) },
      }
    })
  }

  return <Shell version={data.Version} path="/sessions">
    <div className="c-page ss-page">
      <PageBar title="Sessions" count={headerCount(rows.length, totals)}>
        <RefreshButton label="Refresh sessions" busy={busy} onPress={refresh} />
      </PageBar>
      {error && <div className="ss-notice"><Notice tone="bad">{error}</Notice></div>}
      <SessionBrowser rows={rows} workers={data.Workers ?? []} admin onDeleted={removed}
        empty={<>No sessions yet. Run <code>muxd</code> in a project folder to start one.</>} />
    </div>
  </Shell>
}
