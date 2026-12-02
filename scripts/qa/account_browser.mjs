import { spawn } from 'node:child_process'
import { mkdtemp, readFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'

const [chrome, origin, selection, mode] = process.argv.slice(2)
const profile = await mkdtemp(join(tmpdir(), 'muxd-browser-qa-'))
const browser = spawn(chrome, [
  '--headless', '--ignore-certificate-errors', '--disable-background-networking',
  '--no-first-run', '--disable-extensions',
  '--remote-debugging-port=0', '--user-data-dir=' + profile, 'about:blank',
], { stdio: 'ignore', windowsHide: true })
let socket
let nextID = 0
const pending = new Map()

async function until(action, description) {
  const deadline = Date.now() + 6_000
  while (Date.now() < deadline) {
    try {
      const result = await action()
      if (result) return result
    } catch {
      // Poll until Chrome starts or finishes navigation.
    }
    await delay(100)
  }
  throw new Error('Timed out waiting for ' + description)
}

function call(method, params) {
  const id = ++nextID
  return new Promise((resolve, reject) => {
    pending.set(id, { resolve, reject })
    socket.send(JSON.stringify({ id, method, params }))
  })
}

async function evaluate(expression) {
  const result = await call('Runtime.evaluate', { expression, returnByValue: true })
  if (result.exceptionDetails) throw new Error('Browser script failed')
  return result.result.value
}

try {
  const port = await until(async () =>
    (await readFile(join(profile, 'DevToolsActivePort'), 'utf8')).split(/\r?\n/)[0], 'Chrome')
  const tabs = await (await fetch('http://127.0.0.1:' + port + '/json/list')).json()
  socket = new WebSocket(tabs.find(tab => tab.type === 'page').webSocketDebuggerUrl)
  await new Promise((resolve, reject) => {
    socket.addEventListener('open', resolve, { once: true })
    socket.addEventListener('error', reject, { once: true })
  })
  socket.addEventListener('message', event => {
    const reply = JSON.parse(event.data)
    const request = pending.get(reply.id)
    if (!request) return
    pending.delete(reply.id)
    if (reply.error) request.reject(new Error(reply.error.message))
    else request.resolve(reply.result)
  })
  if (mode === 'device') await approveTerminal()
  else await createSession()
} finally {
  socket?.close()
  await new Promise(resolve => {
    if (browser.exitCode !== null) return resolve()
    browser.once('exit', resolve)
    browser.kill()
    setTimeout(resolve, 2_000).unref()
  })
  await rm(profile, { recursive: true, force: true, maxRetries: 4 }).catch(() => {})
}

async function createSession() {
  await call('Page.navigate', { url: origin + '/qa/browser' })
  await until(() => evaluate(`Boolean(document.querySelector('#hub-react h2')?.textContent.includes('Your sessions'))`), 'the React page')
  const workers = await evaluate(`Array.from(document.querySelector('#worker').options).slice(1).map(option => option.text)`)
  if (workers.length !== 2 || workers[0] === workers[1]) throw new Error('Duplicate worker names were ambiguous')
  await evaluate(`(() => {
    const picker = document.querySelector('#worker')
    picker.value = ${JSON.stringify(selection)}
    picker.form.requestSubmit()
    return true
  })()`)
  await until(() => evaluate(`Boolean(document.querySelector('#model'))`), 'worker-specific model choices')
  const selected = await evaluate(`(() => {
    const picker = document.querySelector('#model')
    const model = Array.from(picker.options).find(option => option.text.includes('Hosted fixture (Hub)'))
    if (!model || model.disabled || picker.options.length !== 2) return false
    picker.value = model.value
    picker.form.requestSubmit()
    return true
  })()`)
  if (!selected) throw new Error('Hosted model choice was missing or worker-native model leaked')
  await until(() => evaluate(`Boolean(document.querySelector('[role=status]')?.textContent.includes('/resume') &&
    location.search.includes('session='))`), 'the created session')
  console.log('PASS Chromium rendered React, distinguished duplicate workers, selected a hosted model, and created a resumable session')
}

async function approveTerminal() {
  await call('Page.navigate', { url: origin + '/auth/device' })
  await until(() => evaluate(`Boolean(document.querySelector('#code') && document.body.textContent.includes('Signed in as member-subject'))`),
    'the verified identity on the terminal approval form')
  await evaluate(`(() => {
    const code = document.querySelector('#code')
    code.value = ${JSON.stringify(selection)}
    code.form.requestSubmit()
    return true
  })()`)
  await until(() => evaluate(`Boolean(document.body.textContent.includes('Browser fixture terminal') &&
    document.querySelector('form[action="/auth/device/approve"]'))`), 'the terminal review')
  await evaluate(`document.querySelector('form[action="/auth/device/approve"]').requestSubmit()`)
  await until(() => evaluate(`document.body.textContent.includes('Terminal approved. Return to muxd.')`), 'terminal approval')
  console.log('PASS Chromium completed signed OIDC sign-in and approved the terminal')
}
