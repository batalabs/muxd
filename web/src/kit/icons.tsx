import type { ReactNode } from 'react'

/** Small stroke icons on a 24-unit grid, drawn at 16px by default. Decorative unless labelled. */
function make(paths: ReactNode) {
  return function Icon({ size = 16, label }: { size?: number; label?: string }) {
    return <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.6}
      strokeLinecap="round" strokeLinejoin="round" role={label ? 'img' : undefined} aria-label={label}
      aria-hidden={label ? undefined : true} style={{ flex: 'none', display: 'block' }}>
      {paths}
    </svg>
  }
}

export type IconComponent = ReturnType<typeof make>

export const IconOverview = make(<><rect x="3.5" y="3.5" width="7" height="7" rx="1.5" /><rect x="13.5" y="3.5" width="7" height="7" rx="1.5" /><rect x="3.5" y="13.5" width="7" height="7" rx="1.5" /><rect x="13.5" y="13.5" width="7" height="7" rx="1.5" /></>)
export const IconModel = make(<><rect x="6.5" y="6.5" width="11" height="11" rx="2" /><path d="M9.5 3.5v3M14.5 3.5v3M9.5 17.5v3M14.5 17.5v3M3.5 9.5h3M3.5 14.5h3M17.5 9.5h3M17.5 14.5h3" /></>)
export const IconSessions = make(<><path d="M4.5 6.5a2 2 0 0 1 2-2h11a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H10l-4 3.5v-3.5h0a1.5 1.5 0 0 1-1.5-1.5z" /><path d="M8.5 9h7M8.5 12h4.5" /></>)
export const IconWorkers = make(<><rect x="3.5" y="4.5" width="17" height="11" rx="2" /><path d="M8.5 19.5h7M12 15.5v4" /></>)
export const IconAgents = make(<><rect x="5" y="8" width="14" height="10.5" rx="3" /><path d="M12 8V4.5M9.5 13h.01M14.5 13h.01" /><path d="M2.5 12.5v2.5M21.5 12.5v2.5" /></>)
export const IconLogs = make(<><path d="M5 6.5h14M5 10.5h14M5 14.5h9M5 18.5h6" /></>)
export const IconMemory = make(<><ellipse cx="12" cy="6" rx="7" ry="2.5" /><path d="M5 6v6c0 1.4 3.1 2.5 7 2.5s7-1.1 7-2.5V6" /><path d="M5 12v6c0 1.4 3.1 2.5 7 2.5s7-1.1 7-2.5v-6" /></>)
export const IconSettings = make(<><circle cx="12" cy="12" r="3" /><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z" /></>)
export const IconKey = make(<><circle cx="8" cy="15" r="3.5" /><path d="m10.5 12.5 8-8M15.5 7.5l2.5 2.5M18 5l2 2" /></>)
export const IconMembers = make(<><circle cx="9" cy="8.5" r="3" /><path d="M3.5 19a5.5 5.5 0 0 1 11 0" /><path d="M16 5.8a3 3 0 0 1 0 5.4M17.5 14.2a5.5 5.5 0 0 1 3 4.8" /></>)
export const IconCloud = make(<path d="M7 18.5a4 4 0 0 1-.5-8 5.5 5.5 0 0 1 10.6-1.3A4.5 4.5 0 0 1 17 18.5z" />)
export const IconDevices = make(<><rect x="3.5" y="5" width="12" height="9" rx="1.5" /><path d="M2.5 17.5h14" /><rect x="17" y="8" width="4.5" height="10" rx="1" /></>)
export const IconSearch = make(<><circle cx="11" cy="11" r="6.5" /><path d="m20 20-4.2-4.2" /></>)
export const IconChevronDown = make(<path d="m6 9 6 6 6-6" />)
export const IconClose = make(<path d="M6 6l12 12M18 6 6 18" />)
export const IconRefresh = make(<><path d="M20 11a8 8 0 0 0-14.6-4.5L4 8" /><path d="M4 4v4h4" /><path d="M4 13a8 8 0 0 0 14.6 4.5L20 16" /><path d="M20 20v-4h-4" /></>)
export const IconCheck = make(<path d="m5 12.5 4.5 4.5L19 7.5" />)
export const IconMenu = make(<path d="M4 7h16M4 12h16M4 17h16" />)
export const IconPlus = make(<path d="M12 5v14M5 12h14" />)
export const IconArrowRight = make(<path d="M5 12h14M13 6l6 6-6 6" />)
export const IconArrowLeft = make(<path d="M19 12H5M11 6l-6 6 6 6" />)
