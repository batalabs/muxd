import { Fragment, useEffect, useRef, useState, type ReactNode } from 'react'
import { Card, Empty, cx } from './kit'

/** GET /api/hub/nodes/{id}/system: the worker's machine (internal/machine). */
export type SystemReport = {
  collected_at: string
  machine: {
    hostname: string; os: string; kernel: string; arch: string; cpu_model: string
    cores: number; threads: number; addresses: string[] | null
  }
  cpu: { total: number; cores: number[] | null }
  memory: { total: number; used: number; available: number }
  swap: { total: number; used: number }
  disks: { mount: string; device: string; fstype: string; total: number; used: number; free: number }[] | null
  network: { rx_bytes_per_sec: number; tx_bytes_per_sec: number } | null
  gpus: {
    name: string; utilization: number | null; memory_used_mib: number | null; memory_total_mib: number | null
    temperature_c: number | null; power_watts: number | null
  }[] | null
  drives: { name: string; model: string; size_bytes: number; temperature_c: number | null }[] | null
  processes: { total: number; top: { pid: number; name: string; cpu: number; memory_bytes: number }[] | null }
  load: { one: number; five: number; fifteen: number } | null
  uptime_seconds: number
  running_sessions: string[] | null
}

const pollEvery = 3000
// While reads fail, such as for an offline worker, the wait doubles up to this.
const maxBackoff = 60_000

/** The wait before the next read: pollEvery while reads work, doubling with each failure up to maxBackoff. */
export const nextPoll = (failures: number) => Math.min(maxBackoff, pollEvery * 2 ** Math.min(failures, 10))
const historyLength = 60
const sparkMinSlots = 12

type History = { cpu: number[]; memory: number[]; rx: number[]; tx: number[]; gpu: number[] }
const emptyHistory: History = { cpu: [], memory: [], rx: [], tx: [], gpu: [] }
const push = (list: number[], value: number) => [...list, value].slice(-historyLength)

/**
 * Polls the worker's machine report every 3 s while the page is visible,
 * keeping the last minutes of history for the sparklines.
 */
export function useSystem(nodeID: string, online = true) {
  const [report, setReport] = useState<SystemReport | null>(null)
  const [error, setError] = useState('')
  const [history, setHistory] = useState<History>(emptyHistory)
  const timer = useRef<number | undefined>(undefined)
  useEffect(() => {
    let stopped = false
    let inflight = false
    // An offline worker answers 503 until it is back: start already backed off.
    let failures = online ? 0 : 99
    async function poll() {
      window.clearTimeout(timer.current)
      if (stopped || document.hidden || inflight) return
      inflight = true
      try {
        const response = await fetch('/api/hub/nodes/' + encodeURIComponent(nodeID) + '/system', { headers: { Accept: 'application/json' } })
        if (response.redirected) { window.location.assign('/login'); return }
        const body = await response.json().catch(() => null)
        if (!response.ok || !body) throw new Error(body?.error || body?.Error || 'Could not load machine details.')
        const next = body as SystemReport
        failures = 0
        setReport(next)
        setError('')
        setHistory(h => ({
          cpu: push(h.cpu, next.cpu.total),
          memory: push(h.memory, next.memory.total ? next.memory.used / next.memory.total * 100 : 0),
          rx: push(h.rx, next.network?.rx_bytes_per_sec ?? 0),
          tx: push(h.tx, next.network?.tx_bytes_per_sec ?? 0),
          gpu: push(h.gpu, next.gpus?.[0]?.utilization ?? 0),
        }))
      } catch (err) {
        failures++
        setError(err instanceof Error ? err.message : 'Could not load machine details.')
      } finally {
        inflight = false
        if (!stopped && !document.hidden) timer.current = window.setTimeout(poll, nextPoll(failures))
      }
    }
    // Coming back to the tab reads again at once, unless reads are failing.
    const onVisibility = () => {
      if (document.hidden) return
      if (failures === 0) void poll()
      else timer.current = window.setTimeout(poll, nextPoll(failures))
    }
    document.addEventListener('visibilitychange', onVisibility)
    if (online) void poll()
    else timer.current = window.setTimeout(poll, nextPoll(failures))
    return () => {
      stopped = true
      window.clearTimeout(timer.current)
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [nodeID, online])
  return { report, error, history }
}

// ------------------------------------------------------------------ format

export function bytes(n: number) {
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let i = 0
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++ }
  return (i === 0 || n >= 100 ? Math.round(n) : n.toFixed(1).replace(/\.0$/, '')) + ' ' + units[i]
}
const rate = (n: number) => bytes(n) + '/s'
const pct = (n: number) => (n >= 10 || n === 0 ? Math.round(n) : n.toFixed(1)) + '%'
const share = (used: number, total: number) => (total > 0 ? used / total * 100 : 0)

export function duration(seconds: number) {
  const d = Math.floor(seconds / 86400), h = Math.floor(seconds % 86400 / 3600), m = Math.floor(seconds % 3600 / 60)
  if (d) return `${d}d ${h}h`
  if (h) return `${h}h ${m}m`
  return `${m}m`
}

// ------------------------------------------------------------------ marks

/** A sparkline of the last samples, scaled to max (or to the largest sample). */
export function Sparkline({ values, max, label }: { values: number[]; max?: number; label: string }) {
  const w = 120, h = 32
  const top = Math.max(max ?? 0, ...values, 1e-9)
  // The newest sample is at the right edge. Until there are enough samples
  // the line spans a shorter window, so it is not a stub in one corner.
  const slots = Math.max(values.length, sparkMinSlots)
  const offset = slots - values.length
  const pts = values.map((v, i) => [(offset + i) / (slots - 1) * w, h - 1 - Math.min(v, top) / top * (h - 2)])
  const line = pts.map(([x, y]) => `${x.toFixed(1)},${y.toFixed(1)}`).join(' ')
  return <svg className="mc-spark" viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none" role="img" aria-label={label}>
    {pts.length > 1 && <>
      <polygon className="mc-spark-area" points={`${pts[0][0].toFixed(1)},${h} ${line} ${w},${h}`} />
      <polyline className="mc-spark-line" points={line} vectorEffect="non-scaling-stroke" />
    </>}
  </svg>
}

/** A horizontal meter; it turns amber above 80 % and red above 95 %. */
export function Meter({ value, label }: { value: number; label: string }) {
  const v = Math.max(0, Math.min(100, value))
  return <span className="mc-meter" role="meter" aria-label={label} aria-valuenow={Math.round(v)} aria-valuemin={0} aria-valuemax={100}>
    <span className={cx('mc-fill', v > 95 ? 'mc-fill--bad' : v > 80 && 'mc-fill--warn')} style={{ width: v + '%' }} />
  </span>
}

function StatCard({ label, value, sub, children }: { label: string; value: ReactNode; sub?: ReactNode; children?: ReactNode }) {
  // Value first, then its label, as in the other stat strips.
  return <div className="mc-stat">
    <div className="mc-stat-v">{value}{sub && <small>{sub}</small>}</div>
    <div className="mc-stat-l">{label}</div>
    {children}
  </div>
}

// ------------------------------------------------------------------ sections

export function MachineStats({ report, history }: { report: SystemReport; history: History }) {
  const { cpu, memory, network, gpus } = report
  const gpu = gpus?.[0]
  return <div className="mc-stats">
    <StatCard label="Processor" value={pct(cpu.total)} sub={report.load ? 'load ' + report.load.one.toFixed(2) : undefined}>
      <Sparkline values={history.cpu} max={100} label="Processor use, last few minutes" />
    </StatCard>
    <StatCard label="Memory" value={bytes(memory.used)} sub={'of ' + bytes(memory.total)}>
      <Sparkline values={history.memory} max={100} label="Memory use, last few minutes" />
    </StatCard>
    {network && <StatCard label="Network" value={<span className="mc-net">↓ {rate(network.rx_bytes_per_sec)}</span>} sub={'↑ ' + rate(network.tx_bytes_per_sec)}>
      <Sparkline values={history.rx.map((rx, i) => rx + (history.tx[i] ?? 0))} label="Network traffic, last few minutes" />
    </StatCard>}
    {gpu ? <StatCard label="GPU" value={gpu.utilization === null ? '—' : pct(gpu.utilization)} sub={gpu.temperature_c === null ? undefined : gpu.temperature_c + ' °C'}>
      <Sparkline values={history.gpu} max={100} label="GPU use, last few minutes" />
    </StatCard> : <StatCard label="Processes" value={report.processes.total} sub={report.uptime_seconds ? 'up ' + duration(report.uptime_seconds) : undefined} />}
  </div>
}

export function CoresCard({ report }: { report: SystemReport }) {
  const cores = report.cpu.cores ?? []
  const swap = report.swap
  return <Card title="Processor and memory">
    {cores.length > 0 && <div className="mc-cores">{cores.map((v, i) => <div className="mc-core" key={i}>
      <span className="mc-core-n">{i}</span><Meter value={v} label={'Core ' + i} /><span className="mc-core-v">{pct(v)}</span>
    </div>)}</div>}
    <div className="mc-bars">
      <Bar name="Memory" used={report.memory.used} total={report.memory.total} detail={bytes(report.memory.available) + ' available'} />
      {swap.total > 0 && <Bar name="Swap" used={swap.used} total={swap.total} />}
    </div>
  </Card>
}

function Bar({ name, meta, used, total, detail }: { name: string; meta?: string; used: number; total: number; detail?: string }) {
  return <div className="mc-bar">
    <div className="mc-bar-h">
      <span className="c-p">{name}{meta && <span className="mc-meta"> {meta}</span>}</span>
      <span className="mc-num">{bytes(used)} / {bytes(total)}</span>
    </div>
    <Meter value={share(used, total)} label={name + ' used'} />
    <div className="c-m">{pct(share(used, total))} used{detail && ' · ' + detail}</div>
  </div>
}

export function DisksCard({ report }: { report: SystemReport }) {
  const disks = report.disks ?? []
  const drives = report.drives ?? []
  if (!disks.length && !drives.length) return null
  return <Card title="Storage">
    <div className="mc-bars">{disks.map(d => <Bar key={d.mount} name={d.mount} meta={[d.device !== d.mount && d.device, d.fstype].filter(Boolean).join(' · ')}
      used={d.used} total={d.total} detail={bytes(d.free) + ' free'} />)}</div>
    {drives.length > 0 && <div className="mc-drives">
      <h3 className="mc-h3">Drives</h3>
      {drives.map(d => <div className="mc-drive" key={d.name}>
        <span className="c-p">{d.model}<span className="mc-meta"> {d.name}</span></span>
        <span className="mc-num">{bytes(d.size_bytes)}{d.temperature_c !== null && ' · ' + d.temperature_c + ' °C'}</span>
      </div>)}
    </div>}
  </Card>
}

export function GPUCards({ report }: { report: SystemReport }) {
  const gpus = report.gpus ?? []
  if (!gpus.length) return null
  return <div className="mc-gpus">{gpus.map((g, i) => <Card key={i} title={g.name}>
    <div className="mc-bars">
      <div className="mc-bar">
        <div className="mc-bar-h"><span className="c-p">Use</span><span className="mc-num">{g.utilization === null ? '—' : pct(g.utilization)}</span></div>
        <Meter value={g.utilization ?? 0} label={g.name + ' use'} />
      </div>
      {g.memory_used_mib !== null && g.memory_total_mib !== null && <Bar name="Memory" used={g.memory_used_mib * 1048576} total={g.memory_total_mib * 1048576} />}
    </div>
    <div className="c-m">{[g.temperature_c !== null && g.temperature_c + ' °C', g.power_watts !== null && g.power_watts.toFixed(0) + ' W'].filter(Boolean).join(' · ') || ' '}</div>
  </Card>)}</div>
}

export function ProcessTable({ report }: { report: SystemReport }) {
  const top = report.processes.top ?? []
  return <section>
    <div className="ov-sec-h"><h2 className="c-h2">Top processes</h2><span className="c-count c-sub">{report.processes.total} running</span></div>
    {top.length ? <div className="mc-table" role="table" aria-label="Busiest processes">
      <div className="mc-tr mc-th" role="row">
        <span role="columnheader">Name</span><span role="columnheader" className="mc-pid">PID</span>
        <span role="columnheader" className="mc-r">CPU</span><span role="columnheader" className="mc-r">Memory</span>
      </div>
      {top.map(p => <div className="mc-tr" role="row" key={p.pid}>
        <span role="cell" className="mc-name">{p.name}</span><span role="cell" className="mc-pid mc-num">{p.pid}</span>
        <span role="cell" className="mc-r mc-num">{pct(p.cpu)}</span><span role="cell" className="mc-r mc-num">{bytes(p.memory_bytes)}</span>
      </div>)}
    </div> : <Empty box>No process figures yet.</Empty>}
  </section>
}

export function MachineFacts({ report }: { report: SystemReport | null }) {
  if (!report) return null
  const m = report.machine
  const facts: [string, ReactNode][] = [
    ['Hostname', m.hostname], ['System', m.os], ['Kernel', m.kernel], ['Architecture', m.arch], ['Processor', m.cpu_model],
    ['Cores', m.cores && m.threads ? `${m.cores} cores · ${m.threads} threads` : m.threads ? `${m.threads} threads` : ''],
    ['Uptime', report.uptime_seconds ? duration(report.uptime_seconds) : ''],
    ['Load', report.load ? [report.load.one, report.load.five, report.load.fifteen].map(n => n.toFixed(2)).join(' ') : ''],
    ['Addresses', m.addresses?.length ? <span className="mc-addrs">{m.addresses.map(a => <span key={a}>{a}</span>)}</span> : ''],
  ]
  return <Card title="Machine">
    <div className="c-kv">{facts.filter(([, v]) => v).map(([name, value]) => <Fragment key={name}><span>{name}</span><span>{value}</span></Fragment>)}</div>
  </Card>
}
