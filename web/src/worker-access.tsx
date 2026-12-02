import { useState, type FormEvent } from 'react'
import { Form } from 'react-aria-components'
import { Page, Sheet, Shell } from './layout'
import { nodeHref, plural } from './format'
import { formBody, postForm, useAction } from './forms'
import { Button, ComboField, ConfirmButton, CopyLine, Dot, Empty, Field, IconPlus, Notice } from './kit'

type Grant = { WorkerID: string; MemberID: string; Subject: string }
type Worker = { ID: string; Name: string; Endpoint: string; Local: boolean; Grants: Grant[] | null }
type Pairing = { Hub: string; Code: string; InviteID: string }

export type WorkerAccessData = {
  Page: 'worker_access'; Version: string
  PasswordMode: boolean
  Workers: Worker[] | null
  Members: MemberChoice[] | null
  Pairing?: Pairing
  Notice: string
}

const workerPath = (id: string, action: string) => '/access/workers/' + encodeURIComponent(id) + '/' + action

/** The pairing code is a one-time secret: it lives only in this drawer and is gone once the drawer closes. */
function PairForm({ onDone }: { onDone: (next: WorkerAccessData) => void }) {
  const [pairing, setPairing] = useState<Pairing | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError('')
    try {
      const next = await postForm<WorkerAccessData>('/access/workers/invite', formBody(event))
      setPairing(next.Pairing ?? null)
      onDone({ ...next, Pairing: undefined })
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }
  async function revoke(code: Pairing) {
    setBusy(true)
    setError('')
    try {
      onDone(await postForm<WorkerAccessData>('/access/workers/invites/' + encodeURIComponent(code.InviteID) + '/revoke'))
      setPairing(null)
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }
  if (pairing) return <div className="c-form">
    {error && <Notice tone="bad">{error}</Notice>}
    <p className="st-p">Run this on the worker, then enter the pairing code when it asks:</p>
    <CopyLine label="Join command" value={'muxd worker join ' + pairing.Hub} />
    <div>
      <div className="c-flabel">Pairing code</div>
      <CopyLine label="Pairing code" value={pairing.Code} />
      <p className="c-fdesc">Usable once and expires in ten minutes. It is shown only now.</p>
    </div>
    <div className="c-form-actions">
      <ConfirmButton label="Revoke unused code" title="Revoke this pairing code?" confirmLabel="Revoke code" isDisabled={busy}
        message="The worker cannot join with it. Create a new code to pair it." onConfirm={() => revoke(pairing)} />
    </div>
  </div>
  return <Form className="c-form" onSubmit={submit}>
    {error && <Notice tone="bad">{error}</Notice>}
    <Field label="Worker HTTPS address" name="endpoint" type="url" isRequired autoFocus maxLength={512}
      placeholder="https://build-box.example:4096" description="The address this Hub uses to reach the worker." />
    <div className="c-form-actions">
      <Button type="submit" variant="primary" isDisabled={busy}>Create pairing code</Button>
    </div>
  </Form>
}

type MemberChoice = { ID: string; Name: string }

/** The members to suggest: everyone who is not already granted this worker. */
function grantChoices(members: MemberChoice[] | null, worker: Worker) {
  const granted = new Set((worker.Grants ?? []).map(grant => grant.MemberID))
  return (members ?? []).filter(member => !granted.has(member.ID)).map(member => ({ id: member.ID, label: member.Name }))
}

function GrantForm({ worker, members, passwordMode, onDone }: {
  worker: Worker; members: MemberChoice[] | null; passwordMode: boolean; onDone: (next: WorkerAccessData) => void
}) {
  const action = useAction<WorkerAccessData>(onDone)
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    action.run(workerPath(worker.ID, 'grant'), formBody(event))
  }
  return <Form className="c-form" onSubmit={submit}>
    {action.error && <Notice tone="bad">{action.error}</Notice>}
    <ComboField label={passwordMode ? "Member's username" : 'Identity provider subject'} name="subject" isRequired autoFocus
      maxLength={passwordMode ? 32 : 255} options={grantChoices(members, worker)} emptyText="No other members to suggest"
      description="Owners and admins already see every worker. Grants are for members." />
    <div className="c-form-actions">
      <Button type="submit" variant="primary" isDisabled={action.busy}>Grant access</Button>
    </div>
  </Form>
}

function WorkerRow({ worker, busy, onGrant, run }: {
  worker: Worker; busy: boolean; onGrant: () => void; run: (path: string) => void
}) {
  const grants = worker.Grants ?? []
  const where = worker.Local ? 'This Hub’s own worker, on this computer' : worker.Endpoint
  return <div className="c-row c-row--open ac-workers">
    <Dot color="var(--acc)" />
    <div>
      <a className="c-p" href={nodeHref(worker.ID)}>{worker.Name}</a>
      <div className="c-m">{where}</div>
    </div>
    <div className="ac-grants">
      {grants.length ? <div className="c-tags">{grants.map(grant => <span className="c-tag" key={grant.MemberID}>
        {grant.Subject}
        <ConfirmButton label="Remove" title={'Remove ' + grant.Subject + "'s access to " + worker.Name + '?'} confirmLabel="Remove access"
          isDisabled={busy} message="They no longer see this worker in the terminal or under Your sessions."
          onConfirm={() => run('/access/workers/' + encodeURIComponent(worker.ID) + '/grants/' + encodeURIComponent(grant.MemberID) + '/revoke')} />
      </span>)}</div> : <span className="c-m">No members. Owners and admins see every worker.</span>}
    </div>
    <span className="ml-act lm-act">
      <Button variant="ghost" size="sm" isDisabled={busy} onPress={onGrant}>Grant access</Button>
      <ConfirmButton label="Revoke" title={'Revoke ' + worker.Name + '?'} confirmLabel="Revoke worker" isDisabled={busy}
        message="The worker loses its Hub credential and leaves the Workers list, and members lose access to it. Pair it again to bring it back."
        onConfirm={() => run(workerPath(worker.ID, 'revoke'))} />
    </span>
  </div>
}

export function WorkerAccess({ data: initial }: { data: WorkerAccessData }) {
  const [data, setData] = useState(initial)
  const [drawer, setDrawer] = useState<{ grant?: Worker } | null>(null)
  const action = useAction<WorkerAccessData>(next => setData({ ...next, Pairing: undefined }))
  const workers = data.Workers ?? []
  function granted(next: WorkerAccessData) {
    setData(next)
    setDrawer(null)
    action.setError('')
  }
  return <Shell version={data.Version} path="/access/workers">
    <Page title="Worker access" count={plural(workers.length, 'paired worker')}
      actions={<Button variant="primary" size="sm" onPress={() => setDrawer({})}><IconPlus size={14} />Pair a worker</Button>}
      className="lm-body">
      {data.Notice && <Notice tone="ok">{data.Notice}</Notice>}
      {action.error && <Notice tone="bad">{action.error}</Notice>}
      {workers.length ? <div className="c-list lm-list" aria-busy={action.busy}>
        <div className="c-list-head ac-workers">
          <span /><span>Worker</span><span className="ml-hide">Members who can use it</span><span className="ml-act" />
        </div>
        {workers.map(worker => <WorkerRow key={worker.ID} worker={worker} busy={action.busy}
          onGrant={() => setDrawer({ grant: worker })} run={path => action.run(path)} />)}
      </div> : <Empty box>
        No workers paired yet. Choose <strong>Pair a worker</strong>, then run <code>muxd worker join</code> on the worker
        with the pairing code.
      </Empty>}
    </Page>
    <Sheet open={drawer !== null} onClose={() => setDrawer(null)}
      title={drawer?.grant ? 'Grant access to ' + drawer.grant.Name : 'Pair a worker'}>
      {drawer?.grant ? <GrantForm key={drawer.grant.ID} worker={drawer.grant} members={data.Members} passwordMode={data.PasswordMode} onDone={granted} />
        : drawer && <PairForm onDone={next => { setData(next); action.setError('') }} />}
    </Sheet>
  </Shell>
}
