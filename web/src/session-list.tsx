import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent, type ReactNode } from 'react'
import { Form } from 'react-aria-components'
import { ago, compact, cost, nodeHref } from './format'
import { Dot, Drawer, Empty, SearchField, Select, cx } from './kit'
import { SessionDetail, canAdminister, type Worker } from './session-detail'
import { sessionKey, sessionLinks, sessionTitle, type SessionRow } from './session-live'

// The detail panel sits beside the list on wide screens and opens as a
// drawer over it below this width.
const wideQuery = '(min-width: 1000px)'

function useWide() {
  const [wide, setWide] = useState(() => window.matchMedia(wideQuery).matches)
  useEffect(() => {
    const media = window.matchMedia(wideQuery)
    const update = () => setWide(media.matches)
    media.addEventListener('change', update)
    return () => media.removeEventListener('change', update)
  }, [])
  return wide
}

/** Reads the selected session from the URL: ?session=<id>&worker=<id>. */
function selectedFromURL(rows: SessionRow[]) {
  const params = new URLSearchParams(window.location.search)
  const id = params.get('session'), worker = params.get('worker')
  const row = rows.find(r => r.id === id && (!worker || r.worker_id === worker))
  return row ? sessionKey(row) : ''
}

function writeURL(row: SessionRow | undefined) {
  const url = new URL(window.location.href)
  url.search = ''
  if (row) {
    url.searchParams.set('session', row.id)
    url.searchParams.set('worker', row.worker_id)
  }
  window.history.replaceState(null, '', url)
}

const matches = (row: SessionRow, q: string) => {
  const needle = q.trim().toLowerCase()
  return !needle || row.title.toLowerCase().includes(needle) || row.id.startsWith(needle) || row.workspace.toLowerCase().includes(needle)
}

// localMember is the member filter's value for sessions the Hub has no
// record of, which were started in a terminal on the worker's machine.
const localMember = '\u0000local'
const localLabel = 'Local terminal'
const memberOf = (row: SessionRow) => row.member || localMember

function Row({ row, current, admin, links }: { row: SessionRow; current: boolean; admin: boolean; links: boolean }) {
  const tokens = row.input_tokens + row.output_tokens
  const worker = row.worker_name + (row.worker_online ? '' : ' (offline)')
  return <div className={cx('c-row ss-row', current && 'c-row--current')}>
    <Dot color={row.worker_online ? 'var(--ok)' : 'var(--t4)'} title={row.worker_online ? 'Worker online' : 'Worker offline'} />
    <span className="ss-main">
      <button type="button" className="c-p ss-name ss-open" data-key={sessionKey(row)} aria-current={current ? 'true' : undefined}>{sessionTitle(row)}</button>
      <span className="c-m ss-meta">{[worker, row.model_label, admin ? row.member || localLabel : ''].filter(Boolean).join(' · ')}</span>
    </span>
    {admin && <span className="ss-col ss-cell">{row.member || localLabel}</span>}
    <span className="ss-col ss-cell">{links ? <a className="c-link ss-link" href={nodeHref(row.worker_id)}>{worker}</a> : worker}</span>
    <span className="ss-col ss-cell">{row.model_label}</span>
    <span className="ss-num ss-hide" title={row.stats ? tokens.toLocaleString() + ' tokens' : 'Usage unavailable'}>{row.stats ? compact(tokens) + ' tok' : '–'}</span>
    <span className="ss-num ss-hide">{row.stats ? cost(row.cost) : '–'}</span>
    <span className="ss-when">{ago(row.updated_at)}</span>
  </div>
}

/**
 * A list of sessions with filters, and the selected session's detail beside
 * it on wide screens or in a drawer on narrow ones. With nothing in the URL,
 * a wide screen shows the newest session listed.
 */
export function SessionBrowser({ rows: listed, workers, admin, toolbar, empty, onDeleted }: {
  rows: SessionRow[]; workers: Worker[]; admin: boolean; toolbar?: ReactNode; empty: ReactNode
  onDeleted?: (row: SessionRow) => void
}) {
  const wide = useWide()
  // The open session's detail is read again while it runs; its newer counts replace the listed row's.
  const [fresh, setFresh] = useState<Record<string, SessionRow>>({})
  const onSession = useCallback((s: SessionRow) => setFresh(prev => ({ ...prev, [sessionKey(s)]: s })), [])
  // Sessions deleted from the detail panel leave the list at once.
  const [deleted, setDeleted] = useState<ReadonlySet<string>>(new Set())
  const rows = useMemo(() => listed.filter(r => !deleted.has(sessionKey(r))).map(r => {
    const newer = fresh[sessionKey(r)]
    return newer && Date.parse(newer.updated_at) >= Date.parse(r.updated_at) ? { ...r, ...newer } : r
  }), [listed, fresh, deleted])
  const links = canAdminister()
  const [worker, setWorker] = useState('')
  const [model, setModel] = useState('')
  const [member, setMember] = useState('')
  const [q, setQ] = useState('')
  const [selected, setSelected] = useState(() => selectedFromURL(rows))
  const listRef = useRef<HTMLDivElement>(null)

  const models = useMemo(() => [...new Map(rows.map(r => [r.model, r.model_label || r.model])).entries()]
    .sort((a, b) => a[1].localeCompare(b[1])), [rows])
  const members = useMemo(() => [...new Set(rows.map(memberOf))].sort(), [rows])
  const shown = rows.filter(r => (!worker || r.worker_id === worker) && (!model || r.model === model)
    && (!member || memberOf(r) === member) && matches(r, q))
  const chosen = selected && rows.some(r => sessionKey(r) === selected) ? selected : ''
  const key = chosen || (wide && shown.length ? sessionKey(shown[0]) : '')
  const current = rows.find(r => sessionKey(r) === key)

  const select = (row: SessionRow | undefined) => {
    setSelected(row ? sessionKey(row) : '')
    writeURL(row)
  }
  const onClick = (event: MouseEvent<HTMLDivElement>) => {
    const button = (event.target as HTMLElement).closest<HTMLButtonElement>('button.ss-open')
    if (button) select(rows.find(r => sessionKey(r) === button.dataset.key))
  }
  // Up and Down move between rows; the focused row is selected.
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return
    const buttons = [...(listRef.current?.querySelectorAll<HTMLButtonElement>('button.ss-open') ?? [])]
    const at = buttons.indexOf(document.activeElement as HTMLButtonElement)
    const next = buttons[Math.min(buttons.length - 1, Math.max(0, at + (event.key === 'ArrowDown' ? 1 : -1)))]
    if (!next) return
    event.preventDefault()
    next.focus()
    select(rows.find(r => sessionKey(r) === next.dataset.key))
  }

  const detail = current && <SessionDetail key={key} row={current} links={sessionLinks(current, admin)} admin={admin} onSession={onSession}
    onClose={wide ? undefined : () => select(undefined)}
    onDeleted={() => { setDeleted(prev => new Set(prev).add(key)); select(undefined); onDeleted?.(current) }} />
  // With no sessions at all there is nothing to detail, so the list takes the whole width.
  const aside = wide && rows.length > 0
  return <>
    <div className="c-toolbar">
      <Form role="search" onSubmit={event => event.preventDefault()}>
        <SearchField label="Search sessions" placeholder="Search title, ID or folder" value={q} onChange={setQ} />
      </Form>
      <Select label="Worker" value={worker} onChange={setWorker}
        options={[{ id: '', label: 'All' }, ...workers.map(w => ({ id: w.ID, label: w.Name, detail: w.Online ? undefined : 'offline' }))]} />
      <Select label="Model" value={model} onChange={setModel} options={[{ id: '', label: 'All' }, ...models.map(([id, label]) => ({ id, label }))]} />
      {admin && <Select label="Started by" value={member} onChange={setMember}
        options={[{ id: '', label: 'All people' }, ...members.map(m => ({ id: m, label: m === localMember ? localLabel : m }))]} />}
      {toolbar}
    </div>
    <div className={cx('ss-cols', aside && 'ss-cols--wide')}>
      <div className={cx('c-list ss-list', admin && 'ss-list--admin')} ref={listRef} onKeyDown={onKeyDown} onClick={onClick} aria-label="Sessions" role="group">
        {shown.length ? <>
          <div className="c-list-head ss-row ss-head" aria-hidden="true">
            <span /><span>Session</span>{admin && <span className="ss-col">Started by</span>}<span className="ss-col">Worker</span><span className="ss-col">Model</span>
            <span className="ss-num ss-hide">Tokens</span><span className="ss-num ss-hide">Cost</span><span className="ss-when">Active</span>
          </div>
          {shown.map(row => <Row key={sessionKey(row)} row={row} current={sessionKey(row) === key} admin={admin} links={links} />)}
        </> : <div className="c-body"><Empty box>{rows.length ? 'No sessions match.' : empty}</Empty></div>}
      </div>
      {aside && <aside className="ss-aside" aria-label="Session details">
        {detail || (shown.length > 0 && <p className="c-sub ss-pick">Select a session to see its details.</p>)}
      </aside>}
    </div>
    {!wide && <Drawer open={Boolean(current)} onClose={() => select(undefined)} label="Session details" width={520}>{detail}</Drawer>}
  </>
}
