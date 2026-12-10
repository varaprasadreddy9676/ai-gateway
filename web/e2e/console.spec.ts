import { expect, test, type Page } from '@playwright/test'
import { mkdir } from 'node:fs/promises'
import path from 'node:path'

const root = path.resolve('screenshots')
const accountRows = [
  { id:'acct-codex', name:'Personal Codex', engine:'codex', auth_method:'subscription', health:'up', health_detail:'Authenticated', enabled:true, max_concurrency:2, group_name:'personal', config:{} },
]
const profileRows = [{ id:'prof-chat',name:'chat-fast',kind:'chat',capability:'chat',defaults:{temperature:0.2},timeout_s:90,targets:[{engine:'codex',model:'gpt-5-codex'},{engine:'claude_code',model:'sonnet'}] }]
const apps = [{id:'app-demo',name:'Console demo',disabled:false}]
const requests = { data:[{id:12,profile:'chat-fast',kind:'chat',engine:'codex',model:'gpt-5-codex',started_at:'2026-12-10T09:15:00Z',duration_ms:830,status:'succeeded',input_tokens:22,output_tokens:41}],limit:8,offset:0 }
const usage = {requests:12,failures:1,input_tokens:340,output_tokens:912,duration_ms:23000}

async function mockApi(page:Page) {
  let loginPoll=0
  const rows=[...accountRows]
  await page.addInitScript(()=>{localStorage.setItem('gateway.adminToken','e2e-admin')})
  await page.route('**/admin/v1/accounts', async route=>{
    if(route.request().method()==='POST') { const body=route.request().postDataJSON(); const item={...body,id:'acct-new',health:'unknown',config:{}}; rows.push(item); await route.fulfill({status:201,json:item}); return }
    await route.fulfill({json:rows})
  })
  await page.route('**/admin/v1/accounts/acct-new/login',route=>route.fulfill({status:202,json:{session:{id:'login-1',account_id:'acct-new',status:'pending'}}}))
  await page.route('**/admin/v1/logins/login-1',route=>{ if(route.request().method()==='DELETE') return route.fulfill({status:204,body:''}); loginPoll++; return route.fulfill({json:{id:'login-1',account_id:'acct-new',status:loginPoll<2?'waiting_for_user':'succeeded',verification_url:'https://accounts.example.test/device',user_code:'ABCD-EFGH',output:'Waiting for authentication'}}) })
  await page.route('**/admin/v1/logins/login-1/input',route=>route.fulfill({status:204,body:''}))
  await page.route('**/admin/v1/accounts/acct-new/test',route=>route.fulfill({json:{status:'checked'}}))
  await page.route('**/admin/v1/accounts/*/test',route=>route.fulfill({json:{status:'checked'}}))
  await page.route('**/admin/v1/profiles',route=>route.fulfill({json:profileRows}))
  await page.route('**/admin/v1/profiles/prof-chat',async route=>{if(route.request().method()==='PUT'){await route.fulfill({json:{...profileRows[0],...route.request().postDataJSON()}});return} await route.fulfill({json:profileRows[0]})})
  await page.route('**/admin/v1/applications',route=>route.fulfill({json:apps}))
  await page.route('**/admin/v1/applications/app-demo/accounts',route=>route.fulfill({json:{account_ids:['acct-codex']}}))
  await page.route('**/admin/v1/applications/app-demo/keys',route=>route.fulfill({json:[]}))
  await page.route('**/admin/v1/usage*',route=>route.fulfill({json:usage}))
  await page.route('**/admin/v1/requests*',route=>route.fulfill({json:requests}))
  await page.route('**/admin/v1/system',route=>route.fulfill({status:404,json:{error:{type:'not_found',message:'route not found',request_id:'e2e-404'}}}))
  await page.route('**/v1/chat/completions',route=>route.fulfill({status:200,contentType:'text/event-stream',body:'data: {"id":"chatcmpl-test","choices":[{"delta":{"content":"Hello from the mocked stream."}}]}\n\ndata: {"id":"chatcmpl-test","choices":[{"delta":{},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n'}))
  await page.route('**/v1/tasks',route=>route.fulfill({status:202,json:{id:'task-1',status:'queued',profile:'chat-fast'}}))
  await page.route('**/v1/tasks/task-1/events',route=>route.fulfill({status:200,contentType:'text/event-stream',body:'event: queued\ndata: {}\n\nevent: succeeded\ndata: {"text":"done"}\n\n'}))
  await page.route('**/v1/tasks/task-1',route=>route.fulfill({json:{id:'task-1',status:'succeeded',result:{text:'done'}}}))
  return rows
}
async function open(page:Page,route='/console/') { await mockApi(page); await page.goto(route); await expect(page.getByRole('heading',{level:1}).first()).toBeVisible() }

test('Accounts connect follows the official device-code flow',async({page})=>{
  const rows=await mockApi(page); await page.goto('/console/accounts'); await page.getByRole('button',{name:'Connect account'}).click(); await page.getByLabel('Account name').fill('Work Codex'); await page.getByRole('button',{name:'Continue to sign-in'}).click(); await expect(page.getByRole('heading',{name:'Authenticate account'})).toBeVisible(); await expect(page.getByText('ABCD-EFGH')).toBeVisible(); await expect(page.getByRole('heading',{name:'Connection ready'})).toBeVisible({timeout:5000}); await page.getByRole('button',{name:'Test and finish'}).click(); await expect(page.getByText('Work Codex')).toBeVisible(); expect(rows.some(a=>a.name==='Work Codex')).toBeTruthy()
})

test('Profile editing keeps ordered targets and saves the change',async({page})=>{
  let saved:any
  await mockApi(page); await page.route('**/admin/v1/profiles/prof-chat',async route=>{if(route.request().method()==='PUT'){saved=route.request().postDataJSON();await route.fulfill({json:{...profileRows[0],...saved}})}else await route.fulfill({json:profileRows[0]})})
  await page.goto('/console/profiles'); await page.getByRole('button',{name:'Edit'}).click(); await page.getByRole('button',{name:'Move target down'}).first().click(); await page.getByRole('button',{name:'Save profile'}).click(); await expect.poll(()=>saved?.targets?.[0]?.engine).toBe('claude_code'); await expect(page.getByText('Profile saved')).toBeVisible()
})

test('Playground streams chat output with the selected profile',async({page})=>{
  await open(page,'/console/playground'); await page.getByLabel('Application identity').selectOption('app-demo'); await page.getByLabel('Application key').fill('gwk_test_key'); await page.getByLabel('Prompt').fill('Say hello'); await page.getByRole('button',{name:'Run request'}).click(); await expect(page.getByText('Hello from the mocked stream.')).toBeVisible()
})

test('captures representative screens in light and dark themes',async({page})=>{
  await mkdir(root,{recursive:true})
  const screens=[['overview','/console/'],['accounts','/console/accounts'],['profiles','/console/profiles'],['playground','/console/playground'],['services','/console/services']] as const
  for(const theme of ['light','dark']) for(const [name,url] of screens){ await mockApi(page); await page.addInitScript(t=>localStorage.setItem('gateway.theme',t),theme); await page.goto(url); await expect(page.getByRole('heading',{level:1}).first()).toBeVisible(); if(name==='services') await expect(page.getByText('System status is unavailable')).toBeVisible(); else await page.waitForTimeout(250); await page.screenshot({path:path.join(root,`${name}-${theme}.png`),fullPage:true}) }
})
