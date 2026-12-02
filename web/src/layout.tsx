import { useState, type ReactNode } from 'react'
import { Dialog, Modal, ModalOverlay } from 'react-aria-components'
import {
  Button, Drawer, IconAgents, IconClose, IconCloud, IconDevices, IconKey, IconLogs, IconMembers, IconMemory, IconMenu, IconModel,
  IconOverview, IconSessions, IconSettings, IconWorkers, PageBar, type IconComponent,
} from './kit'
import { ThemeSwitch } from './theme'

type NavItem = { href: string; label: string; icon: IconComponent; detail?: boolean }

function navGroups(): { title?: string; items: NavItem[] }[] {
  const body = document.body.dataset
  const account = body.accountMode === 'true'
  const member = body.memberMode === 'true'
  const local = body.localMode === 'true'
  const password = body.passwordMode === 'true'
  const groups: { title?: string; items: NavItem[] }[] = []
  if (account) {
    groups.push({ title: member ? undefined : 'You', items: [
      { href: '/access/sessions', label: 'Your sessions', icon: IconSessions },
      { href: '/access/devices', label: 'Signed-in devices', icon: IconDevices },
      ...(password ? [{ href: '/access/password', label: 'Change password', icon: IconKey }] : []),
    ] })
  }
  if (member) return groups
  groups.push({ title: account ? 'Hub' : undefined, items: [
    { href: '/', label: 'Dashboard', icon: IconOverview },
    ...(local ? [{ href: '/local/models', label: 'Models', icon: IconModel }] : []),
    { href: '/sessions', label: 'Sessions', icon: IconSessions },
    { href: '/nodes', label: 'Workers', icon: IconWorkers, detail: true },
    { href: '/workers', label: 'Agents', icon: IconAgents, detail: true },
  ] })
  if (account) {
    groups.push({ title: 'Access', items: [
      { href: '/access/workers', label: 'Worker access', icon: IconKey },
      { href: '/access/members', label: 'Members', icon: IconMembers },
      { href: '/access/models', label: 'Models', icon: IconCloud },
    ] })
  }
  groups.push({ title: 'Tools', items: [
    { href: '/logs', label: 'Logs', icon: IconLogs },
    { href: '/memory', label: 'Memory', icon: IconMemory },
    { href: '/settings', label: 'Settings', icon: IconSettings },
  ] })
  return groups
}

function Sidebar({ version, current, detail, onClose }: { version: string; current: string; detail: boolean; onClose?: () => void }) {
  const local = document.body.dataset.localMode === 'true'
  return <nav className="s-side" aria-label="Hub">
    <a className="s-brand" href="/">
      <img src="/static/favicon-32x32.png" width={20} height={20} alt="" />
      <span>muxd</span>
      {version && <span className="s-ver">{version}</span>}
    </a>
    {navGroups().map((group, index) => <div key={index} className="s-group">
      {group.title && <div className="s-gtitle">{group.title}</div>}
      {group.items.map(item => {
        const Icon = item.icon
        const active = item.href === current
        return <a key={item.href} href={item.href} className="s-item"
          aria-current={active ? (detail && item.detail ? 'true' : 'page') : undefined}>
          <Icon size={16} /><span className="s-label">{item.label}</span>
        </a>
      })}
    </div>)}
    <div className="s-theme"><ThemeSwitch /></div>
    <div className="s-foot">
      <span className="c-status c-status--ok s-live" role="status" title={window.location.host}>
        <span className="s-live-text">{local ? 'Local Hub' : 'Connected'}</span>
      </span>
      {onClose ? <Button variant="ghost" size="sm" icon aria-label="Close menu" onPress={onClose}><IconClose size={15} /></Button> :
        <form method="post" action="/logout"><Button type="submit" variant="ghost" size="sm">Log out</Button></form>}
    </div>
  </nav>
}

function PhoneBar({ version, current, detail }: { version: string; current: string; detail: boolean }) {
  const [open, setOpen] = useState(false)
  return <div className="s-mtop">
    <Button variant="ghost" size="sm" icon aria-label="Menu" onPress={() => setOpen(true)}><IconMenu size={16} /></Button>
    <img src="/static/favicon-32x32.png" width={20} height={20} alt="" />
    <span className="s-mtitle">muxd</span>
    <ModalOverlay isOpen={open} onOpenChange={setOpen} isDismissable className="c-overlay s-moverlay">
      <Modal className="s-mdrawer">
        <Dialog aria-label="Menu" className="s-mdialog">
          <Sidebar version={version} current={current} detail={detail} onClose={() => setOpen(false)} />
        </Dialog>
      </Modal>
    </ModalOverlay>
  </div>
}

export function Shell({ version, path, detail = false, children }: { version: string; path: string; detail?: boolean; children: ReactNode }) {
  return <>
    <a className="s-skip" href="#main-content">Skip to content</a>
    <div className="s-app">
      <PhoneBar version={version} current={path} detail={detail} />
      <Sidebar version={version} current={path} detail={detail} />
      <main className="s-main" id="main-content" tabIndex={-1}>{children}</main>
    </div>
  </>
}

/** A page: the sticky page bar and its body. */
export function Page({ title, count, actions, children, className }: {
  title: string; count?: ReactNode; actions?: ReactNode; children: ReactNode; className?: string
}) {
  return <div className="c-page">
    <PageBar title={title} count={count}>{actions}</PageBar>
    <div className={className ? 'c-body ' + className : 'c-body'}>{children}</div>
  </div>
}

/** A right-side drawer with a title bar and a close button. */
export function Sheet({ open, onClose, title, width, children }: { open: boolean; onClose: () => void; title: string; width?: number; children: ReactNode }) {
  return <Drawer open={open} onClose={onClose} label={title} width={width}>
    <div className="dr">
      <div className="dr-h">
        <h2 className="c-h1">{title}</h2>
        <span className="c-spacer" />
        <Button variant="ghost" size="sm" icon aria-label="Close" onPress={onClose}><IconClose size={15} /></Button>
      </div>
      <div className="dr-b">{children}</div>
    </div>
  </Drawer>
}

export async function pageData<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, { ...init, headers: { Accept: 'application/json' } })
  if (response.redirected) {
    window.location.assign('/login')
    throw new Error('Session expired')
  }
  if (!response.ok) throw new Error('Page request failed')
  return response.json()
}

