import { useState, type FormEvent } from 'react'
import { Form } from 'react-aria-components'
import { Page, Shell } from './layout'
import { formBody, useAction } from './forms'
import { Button, Card, Field, Notice } from './kit'

export type ChangePasswordData = { Page: 'change_password'; Version: string; Notice: string }

/** Change password for the signed-in account. The form clears after a change. */
export function ChangePassword({ data: initial }: { data: ChangePasswordData }) {
  const [data, setData] = useState(initial)
  const [generation, setGeneration] = useState(0)
  const action = useAction<ChangePasswordData>(next => {
    setData(next)
    setGeneration(g => g + 1)
  })
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setData({ ...data, Notice: '' })
    action.run('/access/password', formBody(event))
  }
  return <Shell version={data.Version} path="/access/password">
    <Page title="Change password" className="st-body">
      {data.Notice && <Notice tone="ok">{data.Notice}</Notice>}
      <Card>
        <Form key={generation} className="c-form" onSubmit={submit}>
          <p className="st-p">Changing your password signs out your other browsers and terminals.</p>
          {action.error && <Notice tone="bad">{action.error}</Notice>}
          <div className="c-form-grid">
            <Field label="Current password" name="current" type="password" isRequired autoFocus autoComplete="current-password"
              maxLength={256} className="c-wide" />
            <Field label="New password" name="password" type="password" isRequired maxLength={256} description="At least 12 characters." />
            <Field label="Confirm new password" name="confirm" type="password" isRequired maxLength={256} />
          </div>
          <div className="c-form-actions">
            <Button type="submit" variant="primary" isDisabled={action.busy}>Change password</Button>
          </div>
        </Form>
      </Card>
    </Page>
  </Shell>
}
