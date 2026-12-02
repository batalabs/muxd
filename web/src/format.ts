export type SessionCard = {
  ID: string; Title: string; NodeID: string; NodeName: string; Provider: string; Model: string
  Cost: number; Tokens: number; TimeAgo: string; Messages: number
}

export const nodeHref = (id: string) => '/nodes/' + encodeURIComponent(id)
export const money = (n: number, digits = 2) => '$' + n.toFixed(digits)
/** A token count given in thousands, as the Hub's session cards report it: "950 tokens", "12.4k tokens". */
export const tokens = (k: number) => compact(Math.round(k * 1000)) + ' tokens'
export const plural = (n: number, one: string, many = one + 's') => `${n} ${n === 1 ? one : many}`

/** A compact count: 950, 12.4k, 312k, 1.2M. */
export function compact(n: number) {
  const trim = (s: string) => s.replace(/\.0$/, '')
  if (n < 1000) return String(n)
  if (n < 100_000) return trim((n / 1000).toFixed(1)) + 'k'
  if (n < 1_000_000) return Math.round(n / 1000) + 'k'
  return trim((n / 1_000_000).toFixed(1)) + 'M'
}

/** How long until an ISO time: "in 5m", "in 3h", "in 29d", then the date. */
export function until(iso: string, now = Date.now()) {
  const at = Date.parse(iso)
  if (Number.isNaN(at)) return ''
  const s = Math.max(0, Math.round((at - now) / 1000))
  if (s < 60) return 'in under a minute'
  if (s < 3600) return 'in ' + Math.round(s / 60) + 'm'
  if (s < 86400) return 'in ' + Math.round(s / 3600) + 'h'
  if (s < 90 * 86400) return 'in ' + Math.round(s / 86400) + 'd'
  return new Date(at).toLocaleDateString()
}

/** How long ago an ISO time was: "just now", "5m ago", "3h ago", "2d ago", then the date. */
export function ago(iso: string, now = Date.now()) {
  const at = Date.parse(iso)
  if (Number.isNaN(at)) return ''
  const s = Math.max(0, Math.round((now - at) / 1000))
  if (s < 60) return 'just now'
  if (s < 3600) return Math.floor(s / 60) + 'm ago'
  if (s < 86400) return Math.floor(s / 3600) + 'h ago'
  if (s < 30 * 86400) return Math.floor(s / 86400) + 'd ago'
  return new Date(at).toLocaleDateString()
}

/** A cost in dollars, with more digits for amounts under a cent. */
export const cost = (n: number) => money(n, n > 0 && n < 0.01 ? 4 : 2)

/** A message time: the clock time today, else the date and time. Empty when unknown. */
export function stamp(iso: string | undefined, now = new Date()) {
  const at = new Date(iso ?? '')
  if (!iso || Number.isNaN(at.getTime())) return ''
  const time = at.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
  return at.toDateString() === now.toDateString() ? time : at.toLocaleDateString(undefined, { month: 'short', day: 'numeric' }) + ', ' + time
}

/** A full local date and time, for titles and fact lists. */
export const when = (iso: string | undefined) => {
  const at = new Date(iso ?? '')
  return !iso || Number.isNaN(at.getTime()) ? '' : at.toLocaleString()
}
