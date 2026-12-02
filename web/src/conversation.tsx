import { useEffect, useRef, useState } from 'react'
import { stamp, when } from './format'
import { Button, Empty } from './kit'
import { sessionJSON, type LiveTail } from './session-live'

type Tool = {
  name: string; summary: string; input: string; input_truncated?: boolean
  output?: string; output_truncated?: boolean; error?: boolean; done: boolean
}
type Entry = { index: number; role: string; kind: 'text' | 'tool'; at?: string; text?: string; truncated?: boolean; tool?: Tool }
type Page = { entries: Entry[]; start: number; total: number; error?: string }
type State = { url: string; entries: Entry[]; start: number; total: number; error?: string; loading: boolean }

const pageSize = 50

/** Merges a page into the loaded entries by index; a later read of an entry replaces the earlier one. */
function merge(entries: Entry[], page: Entry[]) {
  const byIndex = new Map(entries.map(e => [e.index, e]))
  for (const entry of page) byIndex.set(entry.index, entry)
  return [...byIndex.values()].sort((a, b) => a.index - b.index)
}

const roleName = (role: string) => role === 'user' ? 'You' : 'Assistant'

function Time({ at }: { at?: string }) {
  const text = stamp(at)
  return text ? <time className="ss-time" dateTime={at} title={when(at)}>{text}</time> : null
}

function ToolCall({ entry }: { entry: Entry & { tool: Tool } }) {
  const { tool } = entry
  const state = !tool.done ? 'running' : tool.error ? 'failed' : ''
  return <li className="sc-tool">
    <details>
      <summary>
        <span className="sc-tool-name">{tool.name}</span>
        <span className="sc-tool-sum">{tool.summary}</span>
        {state && <span className={'sc-tool-state' + (tool.error ? ' sc-tool-state--bad' : '')}>{state}</span>}
        <Time at={entry.at} />
      </summary>
      <div className="sc-tool-body">
        <div className="sc-io-h">Input{tool.input_truncated && <span> · shortened</span>}</div>
        {tool.input ? <pre className="sc-io">{tool.input}</pre> : <p className="c-sub">No input.</p>}
        {tool.done && <>
          <div className="sc-io-h">{tool.error ? 'Error' : 'Output'}{tool.output_truncated && <span> · shortened</span>}</div>
          {tool.output ? <pre className="sc-io">{tool.output}</pre> : <p className="c-sub">No output.</p>}
        </>}
      </div>
    </details>
  </li>
}

/**
 * The full conversation of a session: messages with their times, and tool
 * calls as compact entries that open to show their input and output. The
 * latest page loads first; earlier pages load on request. Raising version
 * reads the end again, for live updates. tail is what a running turn has
 * streamed but not stored yet; it shows last, and the view follows new
 * content while its end is in sight.
 */
export function Conversation({ url, version = 0, tail }: { url: string; version?: number; tail?: LiveTail }) {
  const [state, setState] = useState<State>({ url, entries: [], start: 0, total: 0, loading: true })
  const current = state.url === url ? state : { url, entries: [], start: 0, total: 0, loading: true }
  const loaded = useRef(current)
  useEffect(() => { loaded.current = current })
  const end = useRef<HTMLDivElement>(null)
  const following = useRef(false)
  useEffect(() => {
    const marker = end.current
    if (!marker || typeof IntersectionObserver === 'undefined') return
    const observer = new IntersectionObserver(([entry]) => { following.current = entry.isIntersecting })
    observer.observe(marker)
    return () => observer.disconnect()
  })
  const tailSize = (tail?.text.length ?? 0) + (tail?.tool ? 1 : 0)
  useEffect(() => {
    if (following.current) end.current?.scrollIntoView({ block: 'end' })
  }, [current.entries.length, tailSize])

  useEffect(() => {
    let live = true
    const was = loaded.current.url === url && loaded.current.total ? loaded.current : undefined
    // A refresh rereads from just before the old end, so a tool call that
    // was still running gets its result.
    const query = was ? `?start=${Math.max(was.start, was.total - 2)}&limit=200` : `?limit=${pageSize}`
    sessionJSON<Page>(url + query)
      .then(page => {
        if (!live) return
        setState(prev => {
          const base = prev.url === url && was ? prev : { url, entries: [], start: page.start, total: 0, loading: false }
          return { url, entries: merge(base.entries, page.entries), start: Math.min(base.start, page.start), total: page.total, error: page.error, loading: false }
        })
      })
      .catch((error: Error) => { if (live) setState(prev => ({ ...(prev.url === url ? prev : current), url, error: error.message, loading: false })) })
    return () => { live = false }
    // current is read through loaded; only the url and version start a read.
  }, [url, version])

  const earlier = () => {
    const start = Math.max(0, current.start - pageSize)
    setState({ ...current, loading: true })
    sessionJSON<Page>(`${url}?start=${start}&limit=${current.start - start}`)
      .then(page => setState(prev => ({ ...prev, entries: merge(prev.entries, page.entries), start: Math.min(prev.start, page.start), total: page.total, loading: false })))
      .catch((error: Error) => setState(prev => ({ ...prev, error: error.message, loading: false })))
  }

  if (current.error && !current.entries.length) return <p className="c-sub">{current.error}</p>
  if (current.loading && !current.entries.length) return <p className="c-sub">Loading…</p>
  if (!current.entries.length && !tail) return <Empty>No messages yet.</Empty>
  return <div className="sc" aria-busy={current.loading}>
    {current.start > 0 && <div className="sc-more">
      <Button size="sm" isDisabled={current.loading} onPress={earlier}>Show earlier messages</Button>
      <span className="c-sub">{current.start} earlier</span>
    </div>}
    <ol className="ss-msgs">
      {current.entries.map(entry => entry.kind === 'tool' && entry.tool
        ? <ToolCall key={entry.index} entry={entry as Entry & { tool: Tool }} />
        : <li key={entry.index} className={'ss-msg ss-msg--' + entry.role}>
          <div className="ss-msg-h"><span className="ss-role">{roleName(entry.role)}</span><Time at={entry.at} /></div>
          <p>{entry.text}</p>
          {entry.truncated && <p className="c-sub sc-cut">This message is shortened here.</p>}
        </li>)}
      {tail && <LiveEntries tail={tail} />}
    </ol>
    {current.error && <p className="c-sub">{current.error}</p>}
    <div ref={end} className="sc-end" aria-hidden="true" />
  </div>
}

/**
 * The running turn's not-yet-stored text and tool, as they stream in. The
 * text itself is not a live region, so a screen reader is not read every
 * chunk; it hears one short status, then the finished message.
 */
function LiveEntries({ tail }: { tail: LiveTail }) {
  return <>
    <li className="sr-only" role="status">{tail.tool ? 'Assistant is running ' + tail.tool.name : 'Assistant is writing'}</li>
    {tail.text && <li className="ss-msg ss-msg--assistant sc-live">
      <div className="ss-msg-h"><span className="ss-role">Assistant</span><span className="sc-live-dot">writing…</span></div>
      <p>{tail.text}</p>
    </li>}
    {tail.tool && <li className="sc-tool sc-live">
      <div className="sc-tool-row">
        <span className="sc-tool-name">{tail.tool.name}</span>
        <span className="sc-tool-sum">{tail.tool.summary}</span>
        <span className="sc-tool-state">running</span>
      </div>
    </li>}
  </>
}
