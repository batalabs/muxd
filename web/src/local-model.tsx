import { useState } from 'react'
import { Form } from 'react-aria-components'
import { Page, Shell, pageData } from './layout'
import { plural } from './format'
import { Button, ConfirmButton, Dot, Drawer, Empty, Field, FormSelect, IconClose, IconPlus, Notice } from './kit'

type ModelRow = {
  ID: string; Choice: string; ProviderLabel: string; Model: string; OllamaURL: string; KeyStatus: string; Default: boolean
}

export type LocalModelData = {
  Page: 'local_models'; Version: string
  Providers: { ID: string; Label: string }[]
  Models: ModelRow[] | null
  Active: string; Notice: string
  Saved: boolean; Removed: boolean; Defaulted: boolean; Applied: boolean; Restart: boolean
}

const modelAction = (id: string, action: 'default' | 'delete') => '/local/models/' + encodeURIComponent(id) + '/' + action

/** The add/edit form. Native post: the Hub redirects back with the result. */
function ModelForm({ data, row }: { data: LocalModelData; row?: ModelRow }) {
  const [choice, setChoice] = useState(row?.Choice ?? '')
  const providers = data.Providers.map(p => ({ id: p.ID, label: p.Label }))
  const ollama = choice === 'ollama'
  return <Form className="c-form" method="post" action="/local/models">
    {row && <input type="hidden" name="id" value={row.ID} />}
    <div className="c-form-grid">
      <FormSelect label="Provider" name="provider" options={providers} defaultValue={row?.Choice} placeholder="Choose a provider"
        isRequired onChange={setChoice} className="c-wide"
        description="Cloud providers need an API key. Ollama runs models on this computer or your network." />
      <Field label="Model ID" name="model" defaultValue={row?.Model} isRequired autoFocus={!row}
        placeholder={ollama ? 'e.g. qwen3-coder' : 'e.g. glm-5.3 or claude-sonnet'} className="c-wide" />
      {choice && !ollama && <Field label="API key" name="key" type="password" className="c-wide"
        placeholder={row ? 'Leave blank to keep the saved key' : undefined}
        description="Kept in your operating system's credential store, never shown again." />}
      {ollama && <Field label="Ollama URL" name="ollama_url" type="url" defaultValue={row?.OllamaURL}
        placeholder="http://localhost:11434" className="c-wide" />}
    </div>
    <div className="c-form-actions"><Button type="submit" variant="primary">{row ? 'Save changes' : 'Add model'}</Button></div>
  </Form>
}

function ModelDrawer({ data, row, open, onClose }: { data: LocalModelData; row?: ModelRow; open: boolean; onClose: () => void }) {
  const title = row ? 'Edit ' + row.Model : 'Add model'
  return <Drawer open={open} onClose={onClose} label={title}>
    <div className="dr">
      <div className="dr-h">
        <h2 className="c-h1">{title}</h2>
        <span className="c-spacer" />
        <Button variant="ghost" size="sm" icon aria-label="Close" onPress={onClose}><IconClose size={15} /></Button>
      </div>
      <div className="dr-b"><ModelForm key={row?.ID ?? 'new'} data={data} row={row} /></div>
    </div>
  </Drawer>
}

export function LocalModel({ data: initial }: { data: LocalModelData }) {
  const [data, setData] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [drawer, setDrawer] = useState<{ row?: ModelRow } | null>(null)
  const models = data.Models ?? []
  async function act(row: ModelRow, action: 'default' | 'delete') {
    setBusy(true)
    setError('')
    try {
      setData(await pageData<LocalModelData>(modelAction(row.ID, action), { method: 'POST' }))
    } catch {
      setError(action === 'delete' ? 'Could not remove the model.' : 'Could not change the default model.')
    } finally {
      setBusy(false)
    }
  }
  return <Shell version={data.Version} path="/local/models">
    <Page title="Models" count={plural(models.length, 'model') + ' · built-in worker on this computer'}
      actions={<Button variant="primary" size="sm" onPress={() => setDrawer({})}><IconPlus size={14} />Add model</Button>}
      className="lm-body">
      {data.Notice && <Notice tone="ok">{data.Notice}</Notice>}
      {error && <Notice tone="bad">{error}</Notice>}
      {data.Active && <Notice tone="ok">The worker uses {data.Active}, set from a terminal. Add it here to keep it in the list.</Notice>}
      {models.length ? <div className="c-list lm-list" aria-busy={busy}>
        <div className="c-list-head ml-models">
          <span /><span>Model</span><span className="ml-hide">Provider</span><span className="ml-hide">Key</span><span className="ml-act" />
        </div>
        {models.map(row => <div className="c-row ml-models" key={row.ID}>
          <Dot color={row.Default ? 'var(--acc)' : 'var(--t4)'} title={row.Default ? 'Default' : undefined} />
          <div>
            <span className="c-p">{row.Model}</span>
            {row.Default && <> <span className="c-badge lm-default">Default</span></>}
            <div className="c-m lm-meta">{row.ProviderLabel} · {row.KeyStatus}</div>
          </div>
          <span className="ml-cell ml-hide">{row.ProviderLabel}</span>
          <span className="ml-cell ml-hide">{row.KeyStatus}</span>
          <span className="ml-act lm-act">
            {!row.Default && <Button variant="ghost" size="sm" isDisabled={busy} onPress={() => act(row, 'default')}>Make default</Button>}
            <Button variant="ghost" size="sm" isDisabled={busy} onPress={() => setDrawer({ row })}>Edit</Button>
            <ConfirmButton label="Remove" title={'Remove ' + row.Model + '?'} confirmLabel="Remove model" isDisabled={busy}
              message={row.Default ? (models.length > 1 ? 'The next model in the list becomes the default.' :
                'This is your only model. The worker keeps it until muxd stops, then asks for a new one.') :
                'Its saved API key is deleted too.'}
              onConfirm={() => act(row, 'delete')} />
          </span>
        </div>)}
      </div> : <Empty box>
        No models yet. Add a cloud model with its API key, or an Ollama model, and it becomes the default for the built-in worker.
        Add more to switch between them here or with <code>/model</code> in the terminal.
      </Empty>}
    </Page>
    <ModelDrawer data={data} row={drawer?.row} open={drawer !== null} onClose={() => setDrawer(null)} />
  </Shell>
}
