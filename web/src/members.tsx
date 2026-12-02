import { useState } from 'react'
import { Page, Shell } from './layout'
import { plural } from './format'
import { useAction } from './forms'
import { Button, Card, ConfirmButton, CopyLine, Dot, Empty, IconPlus, Notice } from './kit'

type MemberRow = {
  ID: string; Username: string; Role: 'owner' | 'admin' | 'member'; RoleLabel: string
  Removed: boolean; CanManage: boolean; CanPromote: boolean; CanDemote: boolean; You: boolean
}
type CreatedLink = { URL: string; Username: string; Lifetime: string }

export type MembersData = {
  Page: 'members'; Version: string
  PasswordMode: boolean
  Invites: { ID: string; Expires: string }[] | null
  Members: MemberRow[] | null
  Created?: CreatedLink
  Notice: string
}

const memberPath = (id: string, action: string) => '/access/members/' + encodeURIComponent(id) + '/' + action
const roleColor = { owner: 'var(--acc)', admin: 'var(--info)', member: 'var(--t4)' }

/** A new invite or reset link. It is a one-time secret, kept only in page state until dismissed. */
function CreatedCard({ link, onDismiss }: { link: CreatedLink; onDismiss: () => void }) {
  const reset = link.Username !== ''
  return <Card title={reset ? 'Password reset link for ' + link.Username : 'Invite link'}
    action={<Button variant="ghost" size="sm" onPress={onDismiss}>Done</Button>} className="ac-created">
    <p className="st-p">{reset
      ? 'Send this link to ' + link.Username + '. It lets them choose a new password and signs them out of every device.'
      : 'Send this link to the person you are inviting. They choose their own username and password.'}</p>
    <CopyLine label={reset ? 'Password reset link' : 'Invite link'} value={link.URL} />
    <p className="c-fdesc">The link works once and expires in {link.Lifetime}. It is shown only now.</p>
  </Card>
}

function MemberActions({ row, passwordMode, busy, run }: {
  row: MemberRow; passwordMode: boolean; busy: boolean; run: (path: string) => void
}) {
  if (row.Removed) {
    return row.CanManage ? <Button variant="ghost" size="sm" isDisabled={busy} onPress={() => run(memberPath(row.ID, 'restore'))}>Readmit</Button> : null
  }
  return <>
    {row.CanPromote && <Button variant="ghost" size="sm" isDisabled={busy} onPress={() => run(memberPath(row.ID, 'admin'))}>Make admin</Button>}
    {row.CanDemote && <ConfirmButton label="Remove admin" title={'Remove admin from ' + row.Username + '?'} confirmLabel="Remove admin"
      isDisabled={busy} message={row.Username + ' keeps their account as a member.'} onConfirm={() => run(memberPath(row.ID, 'member'))} />}
    {row.CanManage && passwordMode && <Button variant="ghost" size="sm" isDisabled={busy}
      onPress={() => run(memberPath(row.ID, 'reset'))}>Reset password</Button>}
    {row.CanManage && <ConfirmButton label="Remove" title={'Remove ' + row.Username + '?'} confirmLabel="Remove member" isDisabled={busy}
      message={row.Username + ' is signed out of every device and loses worker access. You can readmit them later.'}
      onConfirm={() => run(memberPath(row.ID, 'revoke'))} />}
  </>
}

export function Members({ data: initial }: { data: MembersData }) {
  const [data, setData] = useState(initial)
  const [created, setCreated] = useState<CreatedLink | null>(null)
  const action = useAction<MembersData>(next => {
    if (next.Created) setCreated(next.Created)
    setData({ ...next, Created: undefined })
  })
  const members = data.Members ?? []
  const invites = data.Invites ?? []
  const active = members.filter(m => !m.Removed).length
  return <Shell version={data.Version} path="/access/members">
    <Page title="Members" count={plural(active, 'member') + (active < members.length ? ' · ' + (members.length - active) + ' removed' : '')}
      actions={data.PasswordMode && <Button variant="primary" size="sm" isDisabled={action.busy}
        onPress={() => action.run('/access/members/invite')}><IconPlus size={14} />Create invite link</Button>}
      className="lm-body">
      {data.Notice && <Notice tone="ok">{data.Notice}</Notice>}
      {action.error && <Notice tone="bad">{action.error}</Notice>}
      {created && <CreatedCard link={created} onDismiss={() => setCreated(null)} />}
      {invites.length > 0 && <div className="c-list">
        <div className="c-list-head ac-invites"><span /><span>Unused invite links</span><span className="ml-act" /></div>
        {invites.map(invite => <div className="c-row ac-invites" key={invite.ID}>
          <Dot color="var(--warn)" />
          <div><span className="c-p">Invite link</span><div className="c-m">expires {invite.Expires}</div></div>
          <span className="ml-act">
            <ConfirmButton label="Revoke" title="Revoke this invite link?" confirmLabel="Revoke link" isDisabled={action.busy}
              message="Nobody can join with it any more." onConfirm={() => action.run('/access/members/invites/' + encodeURIComponent(invite.ID) + '/revoke')} />
          </span>
        </div>)}
      </div>}
      {members.length ? <div className="c-list" aria-busy={action.busy}>
        <div className="c-list-head ac-members"><span /><span>Account</span><span className="ml-hide">Role</span><span className="ml-act" /></div>
        {members.map(row => <div className="c-row ac-members" key={row.ID} data-member={row.Username}>
          <Dot color={row.Removed ? 'var(--t4)' : roleColor[row.Role]} />
          <div>
            <span className="c-p">{row.Username}</span>{row.You && <span className="c-sub ac-you"> (you)</span>}
            {row.Removed && <div className="c-m">removed from this Hub</div>}
            <div className="c-m lm-meta">{row.RoleLabel}</div>
          </div>
          <span className="ml-cell ml-hide"><span className="c-badge">{row.RoleLabel}</span></span>
          <span className="ml-act lm-act"><MemberActions row={row} passwordMode={data.PasswordMode} busy={action.busy} run={action.run} /></span>
        </div>)}
      </div> : <Empty box>No members yet.</Empty>}
      <p className="c-sub ac-help">
        {!data.PasswordMode && 'Add a member by granting worker access. '}Members see only the workers granted to them in Worker access.
        Admins see every worker and can manage members; only the owner can make or remove admins. Removing a member signs them
        out of every device; readmitted members sign in again and need a new worker assignment.
      </p>
    </Page>
  </Shell>
}
