import { Form } from 'react-aria-components'
import { Button, Card, CopyLine, Field, FormSelect, Notice } from './kit'

export type NetworkData = {
  Mode: string; ModeLabel: string; PublicOrigin: string; Listen: string
  Addresses: string; CertFile: string; KeyFile: string
  Subject: string; Issuer: string; Expires: string; SANs: string[] | null
  Fingerprint: string; CADownload: boolean
  LocalWorker: string; LocalWorkspace: string; ConfigPath: string
  Overridden: string[] | null; Notice: string; Warning: string; Failed: string
  Modes: { Value: string; Label: string }[] | null
  ConnectCommand: string; ConnectCode: string
}

/** The shared Hub's address, TLS mode and certificate, for the owner and admins. */
export function NetworkSettings({ data }: { data: NetworkData }) {
  return <>
    <Card title="Network">
      {data.Notice && <Notice tone="ok">{data.Notice}</Notice>}
      {data.Warning && <Notice tone="bad">{data.Warning}</Notice>}
      {data.Failed && <Notice tone="bad">{data.Failed}</Notice>}
      <div className="c-kv">
        <span>Public address</span><span>{data.PublicOrigin}</span>
        <span>Listen address</span><span>{data.Listen}</span>
        <span>TLS mode</span><span>{data.ModeLabel} ({data.Mode})</span>
        {data.Fingerprint && <>
          <span>Certificate</span><span>{data.Subject}, issued by {data.Issuer}</span>
          <span>Covers</span><span>{(data.SANs ?? []).join(', ')}</span>
          <span>Expires</span><span>{data.Expires}</span>
          <span>Fingerprint</span><span><code>{data.Fingerprint}</code></span>
        </>}
        <span>Worker here</span><span>{data.LocalWorker}{data.LocalWorkspace && ` (${data.LocalWorkspace})`}</span>
      </div>
      {data.ConnectCommand && <>
        <p className="st-p">Connect your terminal: run this on a new computer, or run <code>muxd</code>,
          choose Connect to a Hub and paste the connect code.</p>
        <CopyLine label="Connect command" value={data.ConnectCommand} />
        <CopyLine label="Connect code" value={data.ConnectCode} />
      </>}
      {data.Fingerprint && <p className="st-p">Devices compare this SHA-256 fingerprint when they first
        connect with <code>muxd setup {data.PublicOrigin}</code>.</p>}
      <div className="c-form-actions">
        {data.CADownload && <a className="c-btn c-btn--sm" href="/network/ca.pem" download>Download CA certificate</a>}
        {data.Fingerprint && <Form method="post" action="/settings/network/renew">
          <Button type="submit" size="sm">Renew certificate now</Button>
        </Form>}
      </div>
    </Card>
    <Card title="Change network settings">
      <p className="st-p">Changes are saved to <code>{data.ConfigPath}</code> and apply when the Hub restarts.
        Changing the address or the certificate makes devices confirm the Hub's fingerprint again.
        Plain HTTP sends everything unencrypted; use it only on a VPN.</p>
      {data.Overridden && data.Overridden.length > 0 && <Notice tone="bad">
        These environment variables override the file on the Hub's computer: {data.Overridden.join(', ')}.</Notice>}
      <Form className="c-form" method="post" action="/settings/network">
        <div className="c-form-grid">
          <FormSelect label="TLS mode" name="tls_mode" defaultValue={data.Mode}
            options={(data.Modes ?? []).map(m => ({ id: m.Value, label: m.Label }))} />
          <Field label="Public address" name="public_origin" defaultValue={data.PublicOrigin} isRequired />
          <Field label="Listen address" name="listen" defaultValue={data.Listen} />
          <Field label="Other names or IPs" name="addresses" defaultValue={data.Addresses}
            description="Built-in certificate only, comma separated" />
          <Field label="Certificate file" name="cert_file" defaultValue={data.CertFile} description="Files mode" />
          <Field label="Key file" name="key_file" defaultValue={data.KeyFile} description="Files mode" />
        </div>
        <div className="c-form-actions"><Button type="submit" variant="primary">Save for next restart</Button></div>
      </Form>
    </Card>
  </>
}
