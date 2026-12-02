import { useState } from 'react'
import { Shell } from './layout'
import { compact, cost } from './format'
import { Conversation } from './conversation'
import { Card, CopyLine, IconArrowLeft, PageBar, StatStrip, Status } from './kit'
import { ResumeSection, SessionFacts, useSessionDetail } from './session-detail'
import { SessionActions } from './session-actions'
import { sessionLinks, sessionTitle, type SessionRow } from './session-live'

export type SessionPageData = { Page: 'session'; Version: string; Session: SessionRow; Admin: boolean }

/** One session's own page: its facts and usage, the resume command, and the whole conversation, kept up to date while it runs. */
export function SessionPage({ data }: { data: SessionPageData }) {
  const [links] = useState(() => sessionLinks(data.Session, data.Admin))
  const state = useSessionDetail(data.Session, links)
  const [renamed, setRenamed] = useState<string>()
  const session = renamed === undefined ? state.session : { ...state.session, title: renamed }
  const back = data.Admin ? '/sessions' : '/access/sessions'
  return <Shell version={data.Version} path={back} detail>
    <div className="c-page">
      <PageBar title={sessionTitle(session)} count={state.running ? <Status tone="acc">Working</Status> : undefined}>
        <a className="c-link sp-back" href={back + '?' + new URLSearchParams({ session: session.id, worker: session.worker_id })}>
          <IconArrowLeft size={12} /> {data.Admin ? 'All sessions' : 'Your sessions'}
        </a>
      </PageBar>
      <div className="c-body sp">
        {session.stats && <StatStrip items={[
          { value: session.message_count.toLocaleString(), label: 'Messages' },
          { value: compact(session.input_tokens), label: 'Input tokens' },
          { value: compact(session.output_tokens), label: 'Output tokens' },
          { value: cost(session.cost), label: 'Cost' },
        ]} />}
        <div className="sp-cols">
          <section className="sp-main" aria-labelledby="sp-conv">
            <h2 id="sp-conv" className="c-h2 sp-h">Conversation</h2>
            {state.error ? <p className="c-sub">{state.error}</p> : <Conversation url={links.messages} version={state.version} tail={state.tail} />}
          </section>
          <aside className="sp-side">
            <Card title="Details">
              <div className="ss-detail sp-detail">
                <SessionActions session={session} links={links} running={state.running}
                  onRenamed={title => { setRenamed(title); state.refresh() }} onDeleted={() => window.location.assign(links.list)} />
                <CopyLine label="Session ID" value={session.id} />
                <SessionFacts session={session} admin={data.Admin} usage={false} />
                <ResumeSection id={session.id} />
              </div>
            </Card>
          </aside>
        </div>
      </div>
    </div>
  </Shell>
}
