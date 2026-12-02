import { useState } from 'react'
import { Page, Shell } from './layout'
import { ago, plural, until, when } from './format'
import { useAction } from './forms'
import { ConfirmButton, Dot, Empty, Notice } from './kit'

/** One signed-in device. Label names the browser and OS ("Chrome on Windows"); SignedIn is an ISO time. */
type Device = { ID: string; Label: string; Kind: string; SignedIn: string; Expires: string; ExpiresAt: string; Current: boolean }

export type DevicesData = { Page: 'devices'; Version: string; Devices: Device[] | null; Notice: string }

const kindLabels: Record<string, string> = { browser: 'Browser', cli: 'Terminal' }
const kindLabel = (kind: string) => kindLabels[kind] ?? kind

/** The signed-in browsers and terminals of the viewer, owners, admins and members alike. */
export function Devices({ data: initial }: { data: DevicesData }) {
  const [data, setData] = useState(initial)
  const action = useAction<DevicesData | { SignedOut: true }>(next => {
    if ('SignedOut' in next) window.location.assign('/login')
    else setData(next)
  })
  const devices = data.Devices ?? []
  return <Shell version={data.Version} path="/access/devices">
    <Page title="Signed-in devices" count={plural(devices.length, 'device')} className="lm-body">
      {data.Notice && <Notice tone="ok">{data.Notice}</Notice>}
      {action.error && <Notice tone="bad">{action.error}</Notice>}
      {devices.length ? <div className="c-list" aria-busy={action.busy}>
        <div className="c-list-head ac-devices">
          <span /><span>Device</span><span className="ml-hide">Kind</span><span className="ml-hide">Signed in</span><span className="ml-hide">Expires</span><span className="ml-act" />
        </div>
        {devices.map(device => <div className={device.Current ? 'c-row ac-devices c-row--current' : 'c-row ac-devices'} key={device.ID}>
          <Dot color={device.Current ? 'var(--acc)' : 'var(--t4)'} />
          <div>
            <span className="c-p">{device.Label}</span>
            {device.Current && <span className="c-badge ac-this">This browser</span>}
            <div className="c-m lm-meta">{kindLabel(device.Kind)} · signed in {ago(device.SignedIn)} · expires {until(device.ExpiresAt)}</div>
          </div>
          <span className="ml-cell ml-hide">{kindLabel(device.Kind)}</span>
          <span className="ml-cell ml-hide" title={when(device.SignedIn)}>{ago(device.SignedIn)}</span>
          <span className="ml-cell ml-hide" title={when(device.ExpiresAt)}>{until(device.ExpiresAt)}</span>
          <span className="ml-act">
            <ConfirmButton label="Sign out" title={device.Current ? 'Sign out this browser?' : 'Sign out ' + device.Label + '?'}
              confirmLabel="Sign out" isDisabled={action.busy}
              message={device.Current ? 'You go back to the sign-in page.'
                : device.Kind === 'cli' ? 'That terminal must sign in again with muxd setup to reach this Hub.'
                  : 'That browser must sign in again to reach this Hub.'}
              onConfirm={() => action.run('/access/devices/' + encodeURIComponent(device.ID) + '/revoke')} />
          </span>
        </div>)}
      </div> : <Empty box>No active devices.</Empty>}
    </Page>
  </Shell>
}
