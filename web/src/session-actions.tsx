import { useEffect, useRef, useState } from 'react'
import { Form } from 'react-aria-components'
import { Button, ConfirmButton, Field, Notice } from './kit'
import { sessionTitle, type SessionLinks, type SessionRow } from './session-live'

/** Posts a session change; the Hub answers JSON, or {"Error": "..."} on failure. */
async function postChange(url: string, body?: URLSearchParams): Promise<Record<string, unknown>> {
  const response = await fetch(url, { method: 'POST', headers: { Accept: 'application/json' }, body })
  if (response.redirected) {
    window.location.assign('/login')
    throw new Error('Sign in again to change this session.')
  }
  const data = await response.json().catch(() => ({}))
  if (!response.ok) throw new Error(typeof data.Error === 'string' ? data.Error : 'The Hub could not change this session.')
  return data
}

/**
 * Rename and Delete for one session. Both need the session's worker online,
 * since the worker holds the session. onRenamed gets the new title;
 * onDeleted runs once the session is gone.
 */
export function SessionActions({ session, links, running, onRenamed, onDeleted }: {
  session: SessionRow; links: SessionLinks; running: boolean
  onRenamed: (title: string) => void; onDeleted: () => void
}) {
  const [editing, setEditing] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const offline = !session.worker_online
  // When the rename form closes, focus goes back to Rename instead of the page body.
  const section = useRef<HTMLElement>(null)
  const refocus = useRef(false)
  useEffect(() => {
    if (editing) refocus.current = true
    else if (refocus.current && !busy) {
      refocus.current = false
      section.current?.querySelector<HTMLButtonElement>('.ss-action-row button')?.focus()
    }
  }, [editing, busy])
  async function run(change: () => Promise<void>) {
    setBusy(true)
    setError('')
    try {
      await change()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  const rename = (form: HTMLFormElement) => run(async () => {
    const title = String(new FormData(form).get('title') ?? '').trim()
    if (!title || title === session.title) { setEditing(false); return }
    const data = await postChange(links.rename, new URLSearchParams({ title }))
    onRenamed(typeof data.title === 'string' ? data.title : title)
    setEditing(false)
  })
  const remove = () => run(async () => {
    await postChange(links.remove)
    onDeleted()
  })
  return <section className="ss-actions" aria-label="Session actions" ref={section}>
    {editing
      ? <Form className="ss-rename" onSubmit={event => { event.preventDefault(); void rename(event.currentTarget) }}>
        <Field label="Session name" name="title" defaultValue={session.title} isRequired maxLength={200} autoFocus />
        <div className="c-form-actions">
          <Button type="submit" size="sm" isDisabled={busy}>Save</Button>
          <Button variant="ghost" size="sm" isDisabled={busy} onPress={() => { setEditing(false); setError('') }}>Cancel</Button>
        </div>
      </Form>
      : <div className="ss-action-row">
        <Button variant="ghost" size="sm" isDisabled={busy || offline} onPress={() => setEditing(true)}>Rename</Button>
        <ConfirmButton label="Delete" title={'Delete “' + sessionTitle(session) + '”?'} confirmLabel="Delete session" isDisabled={busy || offline}
          message={(running ? 'A turn is running; deleting stops it. ' : '') + 'The conversation is removed from the worker and cannot be restored.'}
          onConfirm={() => void remove()} />
        {offline && <span className="c-sub">The worker is offline, so the session cannot be changed now.</span>}
      </div>}
    {error && <Notice tone="bad">{error}</Notice>}
  </section>
}
