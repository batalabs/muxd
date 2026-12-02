import { useEffect, useRef, useState } from 'react'
import { Form } from 'react-aria-components'
import { Shell, pageData } from './layout'
import { plural } from './format'
import { ChipGroup, Empty, Notice, RefreshButton, SearchField, Select, Status, Switch } from './kit'

type LogLine = { Time: string; At: string; Level: string; NodeName: string; Message: string; fresh?: boolean }
export type LogsData = { Page: 'logs'; Version: string; Logs: LogLine[] | null; NodeNames: string[] | null }

type Level = '' | 'error' | 'warn' | 'info' | 'debug'
type LogFilter = { q: string; level: Level; node: string }

const levelColor: Record<string, string> = { error: 'var(--bad)', warn: 'var(--warn)', info: 'var(--info)', debug: 'var(--t3)' }
const levels: { id: Level; label: string; dot?: string }[] = [
  { id: '', label: 'All' },
  ...(['error', 'warn', 'info', 'debug'] as const).map(id => ({ id, label: id[0].toUpperCase() + id.slice(1), dot: levelColor[id] })),
]

function filterFromURL(): LogFilter {
  const params = new URLSearchParams(window.location.search)
  const level = params.get('level') ?? ''
  return {
    q: params.get('q') ?? '',
    level: levels.some(l => l.id === level) ? level as Level : '',
    node: params.get('node') ?? '',
  }
}

/** Today's lines show the clock; older ones the date too. Falls back to the server's UTC text. */
function when(line: LogLine) {
  const at = new Date(line.At)
  if (!line.At || Number.isNaN(at.getTime())) return { text: line.Time, title: line.Time }
  const today = at.toDateString() === new Date().toDateString()
  const clock = at.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
  const text = today ? clock : at.toLocaleDateString([], { month: 'short', day: 'numeric' }) + ' ' + clock.slice(0, 5)
  return { text, title: at.toLocaleString() }
}

function matches(filter: LogFilter, line: LogLine) {
  return (!filter.level || filter.level === line.Level) && (!filter.node || filter.node === line.NodeName) &&
    (!filter.q || line.Message.toLowerCase().includes(filter.q.toLowerCase()))
}

export function Logs({ initial }: { initial: LogsData }) {
  const [data, setData] = useState(initial)
  const [filter, setFilter] = useState(filterFromURL)
  // Live lines are matched against the last applied filter. Reading it from a
  // ref keeps the stream open while the search box is being typed in.
  const applied = useRef(filter)
  const [live, setLive] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  useEffect(() => {
    if (!live) return
    const source = new EventSource('/logs/live')
    source.addEventListener('log', event => {
      const entry = JSON.parse(event.data) as { created_at: string; level: string; node_name: string; message: string }
      const row = { Time: entry.created_at, At: entry.created_at, Level: entry.level, NodeName: entry.node_name, Message: entry.message, fresh: true }
      if (!matches(applied.current, row)) return
      setData(previous => ({ ...previous, Logs: [row, ...(previous.Logs ?? [])].slice(0, 500) }))
    })
    source.onerror = () => {
      setLive(false)
      setError('The live log connection closed.')
    }
    return () => source.close()
  }, [live])

  async function apply(next: LogFilter) {
    setFilter(next)
    applied.current = next
    const query = new URLSearchParams()
    for (const [key, value] of Object.entries(next)) {
      if (value.trim()) query.set(key, value.trim())
    }
    const path = '/logs' + (query.size ? '?' + query.toString() : '')
    setBusy(true)
    setError('')
    try {
      setData(await pageData<LogsData>(path))
      window.history.replaceState(null, '', path)
    } catch {
      setError('Could not load logs.')
    } finally {
      setBusy(false)
    }
  }

  const workers = [{ id: '', label: 'All' }, ...(data.NodeNames ?? []).filter(Boolean).map(node => ({ id: node, label: node }))]
  const lines = data.Logs ?? []
  const filtered = Boolean(filter.q || filter.level || filter.node)
  return <Shell version={data.Version} path="/logs">
    <div className="c-page">
      <header className="c-pagebar">
        <h1 className="c-h1">Logs</h1>
        <span className="c-count">{plural(lines.length, 'line')}</span>
        <span className="c-spacer" />
        {live ? <Status tone="ok">Live</Status> : <Status tone="muted">Paused</Status>}
        <Form onSubmit={event => { event.preventDefault(); void apply(filter) }}>
          <SearchField label="Search logs" placeholder="Search messages" value={filter.q} onChange={q => setFilter({ ...filter, q })} />
        </Form>
      </header>
      <div className="c-toolbar">
        <ChipGroup label="Level" value={filter.level} onChange={level => apply({ ...filter, level })} options={levels} />
        <Select label="Worker" options={workers} value={filter.node} onChange={node => apply({ ...filter, node })} />
        <span className="c-spacer" />
        <Switch isSelected={live} onChange={value => { setError(''); setLive(value) }}>Follow live</Switch>
        <RefreshButton label="Refresh logs" busy={busy} onPress={() => apply(filter)} />
      </div>
      {error && <div className="c-body lg-notice"><Notice tone="bad">{error}</Notice></div>}
      <p className="sr-only" aria-live="polite">{live && lines[0]?.fresh ? `${lines[0].Level}: ${lines[0].Message}` : ''}</p>
      {lines.length ? <ol className="lg-log" aria-busy={busy} aria-label="Log lines">
        {lines.map((line, index) => {
          const time = when(line)
          return <li key={line.At + '/' + line.Message + '/' + index} className={line.fresh ? 'lg-fresh' : undefined}>
            <span className="lg-time" title={time.title}>{time.text}</span>
            <span className="lg-level" style={{ color: levelColor[line.Level] ?? 'var(--t3)' }}>{line.Level}</span>
            <span className="lg-msg wrap">{line.Message}{line.NodeName && <span className="c-sub"> · {line.NodeName}</span>}</span>
          </li>
        })}
      </ol> : <div className="c-body">
        <Empty box>{filtered ? 'No log lines match these filters.' : 'No log lines yet. Workers send their warnings, errors and notable events here; a quiet Hub has few.'}</Empty>
      </div>}
    </div>
  </Shell>
}
