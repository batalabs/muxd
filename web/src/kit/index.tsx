/**
 * Kit: thin, styled wrappers over Adobe React Aria Components, following the Cove kit.
 * Styling lives in internal/hub/static/kit.css; React Aria provides behavior and accessibility.
 */
import { useState, type ReactNode } from 'react'
import {
  Button as AriaButton, type ButtonProps as AriaButtonProps, ComboBox, Dialog, FieldError, Heading, Input, Label, ListBox, ListBoxItem,
  Modal, ModalOverlay, Popover, SearchField as AriaSearchField, Select as AriaSelect, SelectValue, Switch as AriaSwitch,
  Text, TextArea, TextField, ToggleButton, ToggleButtonGroup, type Key,
} from 'react-aria-components'
import { IconCheck, IconChevronDown, IconClose, IconRefresh, IconSearch } from './icons'

export * from './icons'

export const cx = (...c: (string | false | null | undefined)[]) => c.filter(Boolean).join(' ')

// ------------------------------------------------------------------ status

export type Tone = 'ok' | 'bad' | 'warn' | 'muted' | 'acc' | 'info'

export function Dot({ color, title }: { color: string; title?: string }) {
  return <span className="c-dot" style={{ background: color }} title={title} aria-hidden={title ? undefined : true} />
}

export function Status({ tone, children }: { tone: Tone; children: ReactNode }) {
  return <span className={`c-status c-status--${tone}`}>{children}</span>
}

// ------------------------------------------------------------------ buttons

export interface ButtonProps extends AriaButtonProps {
  variant?: 'default' | 'primary' | 'ghost' | 'danger'
  size?: 'sm' | 'md'
  icon?: boolean
}

export function Button({ variant = 'default', size = 'md', icon, className, ...rest }: ButtonProps) {
  return <AriaButton {...rest} className={cx('c-btn', variant !== 'default' && `c-btn--${variant}`,
    size === 'sm' && 'c-btn--sm', icon && 'c-btn--icon', typeof className === 'string' && className)} />
}

export function RefreshButton({ label, busy, onPress }: { label: string; busy: boolean; onPress: () => void }) {
  return <Button variant="ghost" size="sm" icon aria-label={label} isDisabled={busy} onPress={onPress}><IconRefresh size={15} /></Button>
}

// ------------------------------------------------------------------ choices

type Choice<T extends string> = { id: T; label: ReactNode; dot?: string; title?: string }

function ChoiceGroup<T extends string>({ label, value, onChange, options, group, item }: {
  label: string; value: T; onChange: (v: T) => void; options: Choice<T>[]; group: string; item: string
}) {
  return <ToggleButtonGroup aria-label={label} className={group} selectionMode="single" disallowEmptySelection
    selectedKeys={[value]} onSelectionChange={keys => {
      const key = [...keys][0]
      if (key !== undefined) onChange(String(key) as T)
    }}>
    {options.map(o => <ToggleButton key={o.id} id={o.id} className={item} aria-label={o.title}>
      {o.dot && <Dot color={o.dot} />}{o.label}
    </ToggleButton>)}
  </ToggleButtonGroup>
}

/** Single-choice filter chips: "All · Error · Warn". */
export function ChipGroup<T extends string>(props: { label: string; value: T; onChange: (v: T) => void; options: Choice<T>[] }) {
  return <ChoiceGroup {...props} group="c-chips" item="c-chip" />
}

/** A compact segmented control for a few mutually exclusive settings. */
export function Segmented<T extends string>(props: { label: string; value: T; onChange: (v: T) => void; options: Choice<T>[] }) {
  return <ChoiceGroup {...props} group="c-tabs-list c-segs" item="c-tab" />
}

// ------------------------------------------------------------------ fields

export function SearchField({ value, onChange, placeholder = 'Search', label = 'Search' }: {
  value: string; onChange: (v: string) => void; placeholder?: string; label?: string
}) {
  return <AriaSearchField aria-label={label} value={value} onChange={onChange} className="c-search">
    <IconSearch size={14} />
    <Input placeholder={placeholder} />
    <AriaButton className="c-clear" aria-label="Clear search"><IconClose size={14} /></AriaButton>
  </AriaSearchField>
}

// React Aria keys must be non-empty, so an empty value ("All") maps to a sentinel key.
const anyKey = '__any__'
const toKey = (id: string | undefined) => id === undefined ? null : id === '' ? anyKey : id
const fromKey = (key: Key | null) => key == null || key === anyKey ? '' : String(key)

export type Option = { id: string; label: string; detail?: string; disabled?: boolean }

function OptionList({ options }: { options: Option[] }) {
  const items = options.map(option => ({ ...option, key: toKey(option.id) as string }))
  return <Popover className="c-popover" placement="bottom start" offset={4}>
    <ListBox className="c-listbox" items={items}>
      {o => <ListBoxItem id={o.key} className="c-option" textValue={o.label}>
        <span>{o.label}{o.detail && <span className="c-odetail"> · {o.detail}</span>}</span>
        <span className="c-check"><IconCheck size={14} /></span>
      </ListBoxItem>}
    </ListBox>
  </Popover>
}

/** A filter Select that renders as a chip: "Worker All ▾". */
export function Select({ label, value, options, onChange }: {
  label: string; value: string; options: Option[]; onChange: (v: string) => void
}) {
  return <AriaSelect value={toKey(value)} onChange={key => onChange(fromKey(key))}
    disabledKeys={options.filter(o => o.disabled).map(o => toKey(o.id) as string)}>
    <Label className="sr-only">{label}</Label>
    <AriaButton className={cx('c-select-btn', value !== '' && 'c-active')}>
      <span className="c-sel-label" aria-hidden="true">{label}</span>
      <SelectValue>{({ selectedText }) => selectedText}</SelectValue>
      <IconChevronDown size={12} />
    </AriaButton>
    <OptionList options={options} />
  </AriaSelect>
}

/** A form Select. A hidden input carries the real value, so native forms submit it. */

/** A field label inside a sentence: "Display name" reads "display name", while "Provider model ID" keeps its ID. */
const sentence = (label: string) => label.charAt(0).toLowerCase() + label.slice(1)
export function FormSelect({ label, name, options, defaultValue, placeholder, isRequired, isDisabled, description, className, onChange }: {
  label: string; name: string; options: Option[]; defaultValue?: string; placeholder?: string
  isRequired?: boolean; isDisabled?: boolean; description?: string; className?: string; onChange?: (v: string) => void
}) {
  const [value, setValue] = useState(defaultValue)
  return <AriaSelect className={cx('c-field', className)} value={toKey(value)} onChange={key => { setValue(fromKey(key)); onChange?.(fromKey(key)) }}
    placeholder={placeholder} isRequired={isRequired} isDisabled={isDisabled}
    disabledKeys={options.filter(o => o.disabled).map(o => toKey(o.id) as string)}>
    <input type="hidden" name={name} value={value ?? ''} />
    <Label className="c-flabel">{label}</Label>
    <AriaButton className="c-fselect"><SelectValue>{({ selectedText, isPlaceholder, defaultChildren }) => isPlaceholder ? defaultChildren : selectedText}</SelectValue><IconChevronDown size={13} /></AriaButton>
    {description && <Text slot="description" className="c-fdesc">{description}</Text>}
    <FieldError className="c-ferror">{v => v.validationDetails.valueMissing ? 'Choose a ' + sentence(label) + '.' : v.validationErrors.join(' ')}</FieldError>
    <OptionList options={options} />
  </AriaSelect>
}

/** A text field that suggests options as you type. The typed text is what
 * the form submits, so a value that is not in the list still works. */
export function ComboField({ label, name, options, isRequired, autoFocus, maxLength, description, className, emptyText = 'No matches' }: {
  label: string; name: string; options: Option[]; isRequired?: boolean; autoFocus?: boolean
  maxLength?: number; description?: string; className?: string; emptyText?: string
}) {
  const items = options.map(option => ({ ...option, key: option.id }))
  return <ComboBox className={cx('c-field', className)} name={name} formValue="text" allowsCustomValue
    isRequired={isRequired} autoFocus={autoFocus} menuTrigger="focus" defaultItems={items}>
    <Label className="c-flabel">{label}</Label>
    <Input className="c-input" maxLength={maxLength} autoComplete="off" />
    {description && <Text slot="description" className="c-fdesc">{description}</Text>}
    <FieldError className="c-ferror">{v => v.validationDetails.valueMissing ? 'Enter ' + sentence(label) + '.' : v.validationErrors.join(' ')}</FieldError>
    <Popover className="c-popover c-popover--field" placement="bottom start" offset={4}>
      <ListBox className="c-listbox" renderEmptyState={() => <div className="c-option c-odetail">{emptyText}</div>}>
        {(o: Option & { key: string }) => <ListBoxItem id={o.key} className="c-option" textValue={o.label}>
          <span>{o.label}{o.detail && <span className="c-odetail"> · {o.detail}</span>}</span>
        </ListBoxItem>}
      </ListBox>
    </Popover>
  </ComboBox>
}

export function Field({ label, name, defaultValue, type = 'text', isRequired, placeholder, description, step, className, autoFocus, autoComplete, maxLength }: {
  label: string; name: string; defaultValue?: string | number; type?: string; isRequired?: boolean
  placeholder?: string; description?: string; step?: string; className?: string; autoFocus?: boolean
  autoComplete?: string; maxLength?: number
}) {
  return <TextField className={cx('c-field', className)} name={name} type={type} isRequired={isRequired} autoFocus={autoFocus}
    maxLength={maxLength} defaultValue={defaultValue === undefined ? undefined : String(defaultValue)}>
    <Label className="c-flabel">{label}</Label>
    <Input className="c-input" placeholder={placeholder} step={step} min={type === 'number' ? 0 : undefined}
      autoComplete={autoComplete ?? (type === 'password' ? 'new-password' : undefined)} />
    {description && <Text slot="description" className="c-fdesc">{description}</Text>}
    <FieldError className="c-ferror">{v => v.validationDetails.valueMissing ? 'Enter ' + sentence(label) + '.' : v.validationErrors.join(' ')}</FieldError>
  </TextField>
}

/** A selectable line with a Copy button (the clipboard API needs no inline script). */
export function CopyLine({ label, value }: { label: string; value: string }) {
  const [copied, setCopied] = useState(false)
  return <div className="nw-copy">
    <code className="connect-code" aria-label={label}>{value}</code>
    <Button size="sm" aria-label={(copied ? 'Copied ' : 'Copy ') + label.charAt(0).toLowerCase() + label.slice(1)} onPress={() => {
      navigator.clipboard?.writeText(value).then(() => { setCopied(true); setTimeout(() => setCopied(false), 1500) }, () => {})
    }}>{copied ? 'Copied' : 'Copy'}</Button>
  </div>
}

export function AreaField({ label, name, defaultValue, className }: { label: string; name: string; defaultValue?: string; className?: string }) {
  return <TextField className={cx('c-field', className)} name={name} defaultValue={defaultValue}>
    <Label className="c-flabel">{label}</Label>
    <TextArea className="c-input" rows={4} />
  </TextField>
}

export function Switch({ isSelected, onChange, children }: { isSelected: boolean; onChange: (v: boolean) => void; children: ReactNode }) {
  return <AriaSwitch className="c-switch" isSelected={isSelected} onChange={onChange}><span className="c-track" />{children}</AriaSwitch>
}

// ------------------------------------------------------------------ layout

export function PageBar({ title, count, children }: { title: string; count?: ReactNode; children?: ReactNode }) {
  return <header className="c-pagebar">
    <h1 className="c-h1">{title}</h1>
    {count !== undefined && <span className="c-count">{count}</span>}
    <span className="c-spacer" />
    {children}
  </header>
}

export function Card({ title, action, children, className }: { title?: ReactNode; action?: ReactNode; children: ReactNode; className?: string }) {
  return <section className={cx('c-card', className)}>
    {(title || action) && <div className="c-card-h">{title && <h2>{title}</h2>}{action}</div>}
    {children}
  </section>
}

export function StatStrip({ items }: { items: { label: ReactNode; value: ReactNode; sub?: ReactNode }[] }) {
  return <div className="c-strip">
    {items.map((it, i) => <div key={i}>
      <div className="c-v">{it.value}{it.sub && <small>{it.sub}</small>}</div>
      <div className="c-l">{it.label}</div>
    </div>)}
  </div>
}

// ------------------------------------------------------------------ states

export function Empty({ children, box }: { children: ReactNode; box?: boolean }) {
  return <p className={cx('c-empty', box && 'c-empty--box')}>{children}</p>
}

export function Notice({ tone, children }: { tone: 'ok' | 'warn' | 'bad'; children: ReactNode }) {
  return <p className={`c-notice c-notice--${tone}`} role={tone === 'ok' ? 'status' : 'alert'}>{children}</p>
}

// ------------------------------------------------------------------ overlays

/** A right-side sheet. Esc and outside click close it. */
export function Drawer({ open, onClose, label, width = 480, children }: {
  open: boolean; onClose: () => void; label: string; width?: number; children: ReactNode
}) {
  return <ModalOverlay isOpen={open} onOpenChange={o => !o && onClose()} isDismissable className="c-overlay">
    <Modal className="c-drawer" style={{ width }}>
      <Dialog aria-label={label} style={{ outline: 'none', minHeight: '100%' }}>{children}</Dialog>
    </Modal>
  </ModalOverlay>
}

/** A small destructive button that asks for confirmation first. Cancel has focus, so a reflexive Enter is safe. */
export function ConfirmButton({ label, title, message, confirmLabel, isDisabled, onConfirm }: {
  label: string; title: string; message: string; confirmLabel: string; isDisabled?: boolean; onConfirm: () => void
}) {
  const [open, setOpen] = useState(false)
  return <>
    <Button variant="ghost" size="sm" aria-label={title.replace(/\?$/, '')} isDisabled={isDisabled} onPress={() => setOpen(true)}>{label}</Button>
    <ModalOverlay isOpen={open} onOpenChange={setOpen} isDismissable className="c-overlay c-overlay--center">
      <Modal className="c-dialog-modal">
        <Dialog role="alertdialog" className="c-dialog">
          {({ close }) => <>
            <Heading slot="title">{title}</Heading>
            <p>{message}</p>
            <div className="c-actions">
              <Button onPress={close} autoFocus>Cancel</Button>
              <Button variant="danger" onPress={() => { onConfirm(); close() }}>{confirmLabel}</Button>
            </div>
          </>}
        </Dialog>
      </Modal>
    </ModalOverlay>
  </>
}
