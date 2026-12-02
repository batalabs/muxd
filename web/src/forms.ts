import { useState, type FormEvent } from 'react'

/**
 * Posts a form to the Hub the way the dashboard pages do: the Hub answers with
 * the new page data, or {"Error": message} for a refused action. A redirect
 * or a bare 401 means the browser's session ended.
 */
export async function postForm<T>(path: string, body: URLSearchParams = new URLSearchParams()): Promise<T> {
  const response = await fetch(path, { method: 'POST', body, headers: { Accept: 'application/json' } })
  const json = response.redirected ? null : await response.json().catch(() => null)
  if (response.redirected || (response.status === 401 && !json?.Error)) {
    window.location.assign('/login')
    throw new Error('Your session expired. Sign in again.')
  }
  if (!response.ok) throw new Error(json?.Error || 'The Hub could not do that. Try again.')
  return json as T
}

/** The fields of a submitted form, ready for postForm. */
export function formBody(event: FormEvent<HTMLFormElement>) {
  const body = new URLSearchParams()
  new FormData(event.currentTarget).forEach((value, key) => body.append(key, String(value)))
  return body
}

/** Runs one Hub action at a time and keeps its error for the page to show in place. */
export function useAction<T>(onDone: (next: T) => void) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function run(path: string, body?: URLSearchParams) {
    setBusy(true)
    setError('')
    try {
      onDone(await postForm<T>(path, body))
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return { busy, error, setError, run }
}
