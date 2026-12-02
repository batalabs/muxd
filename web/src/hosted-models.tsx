import { useState, type FormEvent } from 'react'
import { Form } from 'react-aria-components'
import { Page, Shell } from './layout'
import { plural } from './format'
import { formBody, postForm } from './forms'
import { Button, ConfirmButton, Dot, Drawer, Empty, Field, FormSelect, IconClose, IconPlus, Notice } from './kit'

type HostedRow = { ID: string; Label: string; Provider: string; ProviderLabel: string; Upstream: string; KeyStatus: string }

export type HostedModelData = {
  Page: 'hosted_models'; Version: string
  Providers: { ID: string; Label: string }[]
  Models: HostedRow[] | null
  Notice: string
  Warning?: string
}

const post = (path: string, body: URLSearchParams) => postForm<HostedModelData>(path, body)

/** Add a model, or replace the key of an existing one. */
function ModelForm({ data, row, onDone }: { data: HostedModelData; row?: HostedRow; onDone: (next: HostedModelData) => void }) {
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError('')
    try {
      const path = row ? '/access/models/' + encodeURIComponent(row.ID) + '/credential' : '/access/models'
      onDone(await post(path, formBody(event)))
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }
  const providers = data.Providers.map(p => ({ id: p.ID, label: p.Label }))
  return <Form className="c-form" onSubmit={submit}>
    {error && <Notice tone="bad">{error}</Notice>}
    <div className="c-form-grid">
      {!row && <>
        <FormSelect label="Provider" name="provider" options={providers} placeholder="Choose a provider" isRequired className="c-wide" />
        <Field label="Provider model ID" name="model" isRequired autoFocus placeholder="e.g. glm-5.3 or claude-sonnet-4-5" className="c-wide" />
        <Field label="Display name" name="label" isRequired placeholder="What members see in /model" className="c-wide" />
      </>}
      <Field label={row ? 'New provider key' : 'Provider key'} name="credential" type="password" isRequired autoFocus={!!row}
        className="c-wide" description="Kept in the Hub's credential store. Members use the model without ever seeing the key." />
    </div>
    <div className="c-form-actions">
      <Button type="submit" variant="primary" isDisabled={busy}>{row ? 'Replace key' : 'Add model'}</Button>
    </div>
  </Form>
}

function ModelDrawer({ data, row, open, onClose, onDone }: {
  data: HostedModelData; row?: HostedRow; open: boolean; onClose: () => void; onDone: (next: HostedModelData) => void
}) {
  const title = row ? 'Replace key for ' + row.Label : 'Add model'
  return <Drawer open={open} onClose={onClose} label={title}>
    <div className="dr">
      <div className="dr-h">
        <h2 className="c-h1">{title}</h2>
        <span className="c-spacer" />
        <Button variant="ghost" size="sm" icon aria-label="Close" onPress={onClose}><IconClose size={15} /></Button>
      </div>
      <div className="dr-b"><ModelForm key={row?.ID ?? 'new'} data={data} row={row} onDone={onDone} /></div>
    </div>
  </Drawer>
}

export function HostedModels({ data: initial }: { data: HostedModelData }) {
  const [data, setData] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [drawer, setDrawer] = useState<{ row?: HostedRow } | null>(null)
  const models = data.Models ?? []
  function done(next: HostedModelData) {
    setData(next)
    setDrawer(null)
    setError('')
  }
  async function remove(row: HostedRow) {
    setBusy(true)
    setError('')
    try {
      done(await post('/access/models/' + encodeURIComponent(row.ID) + '/delete', new URLSearchParams()))
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return <Shell version={data.Version} path="/access/models">
    <Page title="Models" count={plural(models.length, 'model') + ' · hosted on this Hub'}
      actions={<Button variant="primary" size="sm" onPress={() => setDrawer({})}><IconPlus size={14} />Add model</Button>}
      className="lm-body">
      {data.Notice && <Notice tone="ok">{data.Notice}</Notice>}
      {data.Warning && <Notice tone="warn">{data.Warning}</Notice>}
      {error && <Notice tone="bad">{error}</Notice>}
      {models.length ? <div className="c-list lm-list" aria-busy={busy}>
        <div className="c-list-head ml-models">
          <span /><span>Model</span><span className="ml-hide">Provider</span><span className="ml-hide">Key</span><span className="ml-act" />
        </div>
        {models.map(row => {
          const keyed = row.KeyStatus.startsWith('key saved')
          return <div className="c-row ml-models" key={row.ID}>
            <Dot color={keyed ? 'var(--acc)' : 'var(--warn)'} title={row.KeyStatus} />
            <div>
              <span className="c-p">{row.Label}</span>
              <div className="c-m">{row.Upstream}<span className="lm-meta"> · {row.ProviderLabel} · {row.KeyStatus}</span></div>
            </div>
            <span className="ml-cell ml-hide">{row.ProviderLabel}</span>
            <span className="ml-cell ml-hide">{row.KeyStatus}</span>
            <span className="ml-act lm-act">
              <Button variant="ghost" size="sm" isDisabled={busy} onPress={() => setDrawer({ row })}>Replace key</Button>
              <ConfirmButton label="Remove" title={'Remove ' + row.Label + '?'} confirmLabel="Remove model" isDisabled={busy}
                message="Its provider key is deleted from the Hub. Sessions using it ask for another model at their next message."
                onConfirm={() => remove(row)} />
            </span>
          </div>
        })}
      </div> : <Empty box>
        No models yet. Add a provider model with its API key. The Hub keeps the key and runs inference for workers,
        so members can use it with <code>/model</code> in the terminal without seeing the key.
      </Empty>}
    </Page>
    <ModelDrawer data={data} row={drawer?.row} open={drawer !== null} onClose={() => setDrawer(null)} onDone={done} />
  </Shell>
}
