import { useState } from 'react'
import { Segmented } from './kit'

// The inline script in templates/layout.html applies the saved choice before
// first paint; this module keeps it in sync when the viewer changes it.
export type ThemeChoice = 'system' | 'light' | 'dark'

const storageKey = 'muxd_theme'

export function savedTheme(): ThemeChoice {
  try {
    const value = localStorage.getItem(storageKey)
    return value === 'light' || value === 'dark' ? value : 'system'
  } catch {
    return 'system'
  }
}

export function applyTheme(choice: ThemeChoice) {
  const root = document.documentElement
  if (choice === 'system') root.removeAttribute('data-theme')
  else root.setAttribute('data-theme', choice)
  try {
    if (choice === 'system') localStorage.removeItem(storageKey)
    else localStorage.setItem(storageKey, choice)
  } catch {
    // Storage can be blocked; the choice still applies to this page.
  }
}

export function ThemeSwitch() {
  const [choice, setChoice] = useState(savedTheme)
  return <Segmented label="Theme" value={choice} onChange={next => { applyTheme(next); setChoice(next) }}
    options={[{ id: 'system', label: 'System' }, { id: 'light', label: 'Light' }, { id: 'dark', label: 'Dark' }]} />
}
