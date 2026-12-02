import { useEffect, useRef, useState } from 'react'

export type SessionRow = {
  id: string; worker_id: string; worker_name: string; worker_online: boolean; workspace: string
  model: string; model_label: string; title: string; created_at: string; updated_at: string
  stats: boolean; input_tokens: number; output_tokens: number; message_count: number; cost: number
  member?: string
}

/** What a running turn streams before it is stored: reply text, or a tool starting. */
export type StreamEvent = { kind: 'delta'; text: string } | { kind: 'tool'; name: string; summary: string }

/** The not-yet-stored end of a running turn, shown under the conversation. */
export type LiveTail = { text: string; tool?: { name: string; summary: string } }

/** Where a session's data is read and changed: the admin routes, or the member's own. */
export type SessionLinks = { detail: string; messages: string; events: string; page: string; rename: string; remove: string; list: string }

export function sessionLinks(row: { worker_id: string; id: string }, admin: boolean): SessionLinks {
  const path = encodeURIComponent(row.worker_id) + '/' + encodeURIComponent(row.id)
  if (admin) {
    const base = '/sessions/' + path
    return { detail: base + '/detail', messages: base + '/messages', events: base + '/events', page: base,
      rename: base + '/rename', remove: base + '/delete', list: '/sessions' }
  }
  const base = '/access/sessions/' + path
  return { detail: base, messages: base + '/messages', events: base + '/events', page: base + '/view',
    rename: base + '/rename', remove: base + '/delete', list: '/access/sessions' }
}

export const sessionKey = (row: { worker_id: string; id: string }) => row.worker_id + '/' + row.id
export const sessionTitle = (row: { title: string }) => row.title || 'Untitled session'

/** Reads JSON from a session route. A sign-in redirect goes to the login page. */
export async function sessionJSON<T>(url: string): Promise<T> {
  const response = await fetch(url, { headers: { Accept: 'application/json' } })
  if (response.redirected) {
    window.location.assign('/login')
    throw new Error('Sign in again to see this session.')
  }
  if (!response.ok) throw new Error(response.status === 404 ? 'This session is no longer available.' : 'The Hub could not load this session.')
  return response.json()
}

/**
 * Follows a session's live events while the tab is visible. onChange runs,
 * a moment after the last event, whenever the worker has stored something
 * new or a turn starts or ends. onStream gets the reply's text as it
 * streams and each tool a step starts, before they are stored. Returns
 * whether a turn is running, once the Hub has said.
 */
export function useLive(url: string, enabled: boolean, onChange: () => void, onStream?: (event: StreamEvent) => void): boolean | undefined {
  const [running, setRunning] = useState<{ url: string; running: boolean }>()
  const change = useRef(onChange)
  const stream = useRef(onStream)
  useEffect(() => { change.current = onChange; stream.current = onStream })
  useEffect(() => {
    if (!enabled) return
    let source: EventSource | undefined
    let timer = 0
    const changed = () => {
      window.clearTimeout(timer)
      timer = window.setTimeout(() => change.current(), 300)
    }
    const open = () => {
      if (source || document.hidden) return
      source = new EventSource(url)
      source.addEventListener('status', event => {
        try {
          setRunning({ url, running: Boolean(JSON.parse((event as MessageEvent<string>).data).running) })
        } catch { /* a malformed event changes nothing */ }
        changed()
      })
      source.addEventListener('changed', changed)
      source.addEventListener('delta', event => {
        try {
          const text = String(JSON.parse((event as MessageEvent<string>).data).text ?? '')
          if (text) stream.current?.({ kind: 'delta', text })
        } catch { /* ignore */ }
      })
      source.addEventListener('tool', event => {
        try {
          const data = JSON.parse((event as MessageEvent<string>).data)
          stream.current?.({ kind: 'tool', name: String(data.name ?? ''), summary: String(data.summary ?? '') })
        } catch { /* ignore */ }
      })
    }
    const close = () => {
      source?.close()
      source = undefined
    }
    const onVisibility = () => {
      if (document.hidden) return close()
      // Catch up on what happened while the tab was hidden.
      open()
      changed()
    }
    open()
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      close()
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [url, enabled])
  return running?.url === url ? running.running : undefined
}
