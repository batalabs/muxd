import { useCallback, useEffect, useRef, useState } from 'react'
import { Form } from 'react-aria-components'
import { Sheet } from './layout'
import { ago, cost, nodeHref, stamp, when } from './format'
import { Conversation } from './conversation'
import { SessionActions } from './session-actions'
import { Button, CopyLine, Empty, FormSelect, IconArrowRight, IconClose, Status } from './kit'
import { sessionJSON, sessionKey, sessionTitle, useLive, type LiveTail, type SessionLinks, type SessionRow, type StreamEvent } from './session-live'

// maxTail caps the streamed text kept for the live tail; the end is kept.
const maxTail = 20000

export { sessionKey, sessionTitle, type SessionRow } from './session-live'
export type Worker = { ID: string; Name: string; Workspace: string; Online: boolean }
export type Model = { id: string; label: string; source: string; disabled?: string }
type Preview = { role: string; at?: string; text: string; truncated?: boolean }
export type Detail = { session: SessionRow; running: boolean; preview: Preview[]; preview_error?: string }

/** Whether the signed-in person may open the Hub's admin pages, such as a worker's page. */
export const canAdminister = () => document.body.dataset.memberMode !== 'true'

/**
 * Loads the detail of one session: fresh counts, whether a turn runs, and a
 * preview of its latest messages. While the session is open it follows the
 * session's live events and reads the detail again when something changes.
 * version counts those changes, for views that show more of the session.
 */
export function useSessionDetail(row: SessionRow, links: SessionLinks) {
  const [state, setState] = useState<{ url: string; detail?: Detail; error?: string; version: number }>({ url: '', version: 0 })
  const [reads, setReads] = useState(0)
  const url = links.detail
  useEffect(() => {
    let live = true
    sessionJSON<Detail>(url)
      .then(detail => { if (live) setState(prev => ({ url, detail, version: prev.url === url ? prev.version : 0 })) })
      .catch((error: Error) => { if (live) setState(prev => ({ ...prev, url, error: error.message })) })
    return () => { live = false }
  }, [url, reads])
  // The part of a running turn that streamed in but is not stored yet. A
  // reread of the stored conversation includes it, so it is cleared then.
  const [tail, setTail] = useState<{ url: string; tail: LiveTail }>()
  const refresh = useCallback(() => {
    setReads(n => n + 1)
    setState(prev => ({ ...prev, version: prev.version + 1 }))
    setTail(undefined)
  }, [])
  // The worker says a turn runs a moment before it stores the message that
  // started it, so the read on "running" can miss it. When a step starts
  // streaming, read the stored conversation once more, keeping the tail.
  const streaming = useRef(false)
  useEffect(() => { if (!tail) streaming.current = false }, [tail])
  const onStream = useCallback((event: StreamEvent) => {
    if (!streaming.current) {
      streaming.current = true
      setState(prev => ({ ...prev, version: prev.version + 1 }))
    }
    setTail(prev => {
      const base = prev?.url === url ? prev.tail : { text: '' }
      return event.kind === 'delta'
        ? { url, tail: { ...base, text: (base.text + event.text).slice(-maxTail) } }
        : { url, tail: { ...base, tool: { name: event.name, summary: event.summary } } }
    })
  }, [url])
  const current = state.url === url ? state : { url, version: 0, detail: undefined, error: undefined }
  const live = useLive(links.events, row.worker_online, refresh, onStream)
  const running = live ?? current.detail?.running ?? false
  return {
    ...current, session: current.detail?.session ?? row, running, refresh,
    tail: running && tail?.url === url ? tail.tail : undefined,
  }
}

/** The facts of a session: where it runs, its model, times and usage. */
export function SessionFacts({ session, admin, usage = true }: { session: SessionRow; admin: boolean; usage?: boolean }) {
  const worker = <Status tone={session.worker_online ? 'ok' : 'muted'}>{session.worker_name}{session.worker_online ? '' : ' · offline'}</Status>
  return <dl className="ss-facts">
    <dt>Worker</dt>
    <dd>{canAdminister() ? <a className="c-link" href={nodeHref(session.worker_id)}>{worker}</a> : worker}</dd>
    {admin && <><dt>Started by</dt><dd>{session.member || <span className="c-sub">Local terminal (no Hub account)</span>}</dd></>}
    {session.workspace && <><dt>Project folder</dt><dd><code className="c-code">{session.workspace}</code></dd></>}
    <dt>Model</dt><dd>{session.model_label || session.model}</dd>
    <dt>Created</dt><dd>{when(session.created_at)}</dd>
    <dt>Last active</dt><dd>{when(session.updated_at)} <span className="c-sub ss-ago">· {ago(session.updated_at)}</span></dd>
    {session.stats ? usage && <>
      <dt>Input tokens</dt><dd className="ss-num">{session.input_tokens.toLocaleString()}</dd>
      <dt>Output tokens</dt><dd className="ss-num">{session.output_tokens.toLocaleString()}</dd>
      <dt>Cost</dt><dd className="ss-num">{cost(session.cost)}</dd>
      <dt>Messages</dt><dd className="ss-num">{session.message_count.toLocaleString()}</dd>
    </> : <><dt>Usage</dt><dd className="c-sub">{session.worker_online ? 'Not reported by the worker' : 'Shown when the worker is online'}</dd></>}
  </dl>
}

/** The "Continue in terminal" section: the /resume command to paste. */
export function ResumeSection({ id }: { id: string }) {
  return <section className="ss-sec" aria-labelledby="ss-resume">
    <h3 id="ss-resume" className="ss-h3">Continue in terminal</h3>
    <CopyLine label="Resume command" value={'/resume ' + id} />
    <p className="c-sub ss-note">Run <code>muxd</code> connected to this Hub, then paste.</p>
  </section>
}

/** The detail panel of a session list. */
export function SessionDetail({ row, links, admin, onClose, onSession, onDeleted }: {
  row: SessionRow; links: SessionLinks; admin: boolean; onClose?: () => void; onSession?: (session: SessionRow) => void
  onDeleted?: () => void
}) {
  const state = useSessionDetail(row, links)
  const [all, setAll] = useState(false)
  // A rename shows at once; the next read of the session confirms it.
  const [renamed, setRenamed] = useState<string>()
  const session = renamed === undefined ? state.session : { ...state.session, title: renamed }
  // Hand fresh counts back to the list, so its row does not go stale while the session runs.
  const fresh = state.detail?.session
  useEffect(() => { if (fresh) onSession?.(fresh) }, [fresh, onSession])
  const onRenamed = (title: string) => {
    setRenamed(title)
    onSession?.({ ...state.session, title, updated_at: new Date().toISOString() })
    state.refresh()
  }
  return <div className="ss-detail">
    <div className="ss-detail-h">
      <h2 className="ss-title">{sessionTitle(session)}</h2>
      {state.running && <Status tone="acc">Working</Status>}
      {onClose && <Button variant="ghost" size="sm" icon aria-label="Close" onPress={onClose}><IconClose size={15} /></Button>}
    </div>
    <a className="c-link ss-open-page" href={links.page}>Open session page <IconArrowRight size={12} /></a>
    <SessionActions session={session} links={links} running={state.running} onRenamed={onRenamed}
      onDeleted={() => (onDeleted ? onDeleted() : window.location.assign(links.list))} />
    <CopyLine label="Session ID" value={session.id} />
    <SessionFacts session={session} admin={admin} />
    <ResumeSection id={session.id} />
    <section className="ss-sec" aria-labelledby="ss-preview" aria-busy={!state.detail && !state.error}>
      <h3 id="ss-preview" className="ss-h3">Latest messages</h3>
      {state.error ? <p className="c-sub">{state.error}</p>
        : !state.detail ? <p className="c-sub">Loading…</p>
        : state.detail.preview_error ? <p className="c-sub">{state.detail.preview_error}</p>
        : state.detail.preview.length ? <ol className="ss-msgs">
          {state.detail.preview.map((msg, i) => <li key={i} className={'ss-msg ss-msg--' + msg.role}>
            <div className="ss-msg-h">
              <span className="ss-role">{msg.role === 'user' ? 'You' : 'Assistant'}</span>
              {stamp(msg.at) && <time className="ss-time" dateTime={msg.at} title={when(msg.at)}>{stamp(msg.at)}</time>}
            </div>
            <p>{msg.text}</p>
          </li>)}
        </ol> : <Empty>No messages yet.</Empty>}
      {state.detail && !state.detail.preview_error && state.detail.preview.length > 0 &&
        <div className="ss-all"><Button size="sm" onPress={() => setAll(true)}>View all messages</Button></div>}
    </section>
    <Sheet open={all} onClose={() => setAll(false)} title={sessionTitle(session)} width={720}>
      <Conversation url={links.messages} version={state.version} tail={state.tail} />
    </Sheet>
  </div>
}

/** The New session form: a worker, then one of its models. Posts the plain form, so the Hub redirects to the new session. */
export function NewSessionForm({ workers, models, initialWorker }: { workers: Worker[]; models: Record<string, Model[] | null>; initialWorker: string }) {
  const online = workers.filter(w => w.Online)
  const [worker, setWorker] = useState(online.some(w => w.ID === initialWorker) ? initialWorker : online[0]?.ID ?? '')
  if (!online.length) return <Empty box>None of your workers is online. Start a worker, then try again.</Empty>
  const choices = models[worker] ?? []
  const available = choices.some(m => !m.disabled)
  const current = online.find(w => w.ID === worker)
  return <Form className="ss-form" method="post" action="/access/sessions">
    <FormSelect label="Worker" name="worker" isRequired defaultValue={worker} onChange={setWorker}
      options={online.map(w => ({ id: w.ID, label: w.Name, detail: w.ID.slice(0, 8) }))} />
    {current && <p className="c-sub">Project folder <code className="c-code">{current.Workspace}</code></p>}
    <FormSelect key={worker} label="Model" name="model" isRequired isDisabled={!available} placeholder="Choose a model"
      options={choices.map(m => ({ id: m.id, label: m.label, detail: m.disabled ? m.source + ' · ' + m.disabled : m.source, disabled: Boolean(m.disabled) }))} />
    {!available && <p className="c-sub">No model is available on this worker.</p>}
    <div className="ss-form-act"><Button type="submit" variant="primary" isDisabled={!available}>Create session</Button></div>
  </Form>
}
