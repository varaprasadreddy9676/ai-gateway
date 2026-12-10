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
const adminTask = {id:'task-admin-1',application:'Console demo',application_id:'app-demo',profile:'chat-fast',engine:'codex',account:'Personal Codex',account_id:'acct-codex',status:'succeeded',attempt:1,created_at:'2026-12-10T09:00:00Z',started_at:'2026-12-10T09:00:01Z',duration_ms:4000}
const adminTaskDetails = {task:adminTask,request:{application:{id:'app-demo',name:'Console demo'},profile:'chat-fast',instructions:'Explain this request',inline_files:[],uploaded_files:[],output_schema:null,submitted_at:'2026-12-10T09:00:00Z'},timeline:[{id:1,type:'attempt_started',attempt:1,timestamp:'2026-12-10T09:00:01Z',offset_ms:1000,data:{engine:'codex',model:'gpt-6.2-sol',account_id:'acct-codex',account_name:'Personal Codex'}},{id:2,type:'result',attempt:1,timestamp:'2026-12-10T09:00:04Z',offset_ms:4000,data:{text:'The final answer is **42**.'}}],response:{text:'The final answer is **42**.',structured:null,usage:{input_tokens:4,output_tokens:61},error:null,artifacts:[]},events:[],result_summary:{input_tokens:4,output_tokens:61},artifacts:[],attempts:[{attempt:1,status:'succeeded',engine:'codex',model:'gpt-6.2-sol',account:'Personal Codex',started_at:'2026-12-10T09:00:01Z',ended_at:'2026-12-10T09:00:04Z',duration_ms:3000}]}

test.beforeEach(async ({page})=>{ page.on('dialog',dialog=>{ void dialog.dismiss(); throw new Error(`Unexpected native dialog: ${dialog.type()}`) }) })

async function mockApi(page:Page) {
  let loginPoll=0
  const rows=[...accountRows]
  const applicationRows=[...apps]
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
  await page.route('**/admin/v1/accounts/*/models/refresh',route=>route.fulfill({status:202,body:''}))
  await page.route('**/admin/v1/accounts/*/models',route=>route.fulfill({json:{models:[],last_refreshed_at:null,last_error:''}}))
  await page.route('**/admin/v1/profiles',route=>route.fulfill({json:profileRows}))
  await page.route('**/admin/v1/profiles/prof-chat',async route=>{if(route.request().method()==='PUT'){await route.fulfill({json:{...profileRows[0],...route.request().postDataJSON()}});return} await route.fulfill({json:profileRows[0]})})
  await page.route('**/admin/v1/applications',async route=>{if(route.request().method()==='POST'){const body=route.request().postDataJSON();const app={id:'app-new',name:body.name,disabled:false};applicationRows.push(app);await route.fulfill({status:201,json:app});return}await route.fulfill({json:applicationRows})})
  await page.route('**/admin/v1/applications/app-demo/accounts',route=>route.fulfill({json:{account_ids:['acct-codex']}}))
  const keys:{id:string;prefix:string;created_at:string;last_used_at?:string;revoked?:boolean}[]=[]
  await page.route('**/admin/v1/applications/*/keys',async route=>{if(route.request().method()==='POST'){const key={id:`key-${keys.length+1}`,prefix:'gwk_demo',created_at:'2026-12-10T09:00:00Z'};keys.push(key);await route.fulfill({status:201,json:{id:key.id,prefix:key.prefix,key:'gwk_demo_once'}});return}await route.fulfill({json:keys})})
  await page.route('**/admin/v1/applications/app-demo/details',route=>route.fulfill({json:{application:{id:'app-demo',name:'Console demo',disabled:false},allowed_accounts:[{id:'acct-codex',name:'Personal Codex'}],keys,request_volume_7d:usage,last_activity:'2026-12-10T09:15:00Z'}}))
  await page.route('**/admin/v1/accounts/acct-codex/details',route=>route.fulfill({json:{account:accountRows[0],applications:[{id:'app-demo',name:'Console demo',disabled:false}],recent_requests:requests.data,active_tasks:[],login_expires_at:null,last_health_check:'2026-12-10T09:00:00Z',engine_version:'1.2.3'}}))
  await page.route('**/admin/v1/overview*',route=>route.fulfill({json:{requests:12,failures:1,success_rate:91.7,active_tasks:1,queued_tasks:2,connected_accounts:1,issues:[]}}))
  await page.route('**/admin/v1/activity/series*',route=>route.fulfill({json:{data:[{bucket:'2026-12-09T00:00:00Z',requests:4,failures:0,tokens:30},{bucket:'2026-12-10T00:00:00Z',requests:8,failures:1,tokens:50}]}}))
  await page.route('**/admin/v1/tasks?*',route=>route.fulfill({json:{data:[adminTask],limit:50,offset:0}}))
  await page.route('**/admin/v1/tasks/task-admin-1/cancel',route=>route.fulfill({json:{task:{...adminTask,status:'cancelled'}}}))
  await page.route('**/admin/v1/tasks/task-admin-1',route=>route.fulfill({json:adminTaskDetails}))
  await page.route('**/admin/v1/usage*',route=>route.fulfill({json:usage}))
  await page.route('**/admin/v1/requests*',route=>route.fulfill({json:requests}))
  await page.route('**/admin/v1/system',route=>route.fulfill({status:404,json:{error:{type:'not_found',message:'route not found',request_id:'e2e-404'}}}))
  await page.route('**/v1/chat/completions',route=>route.fulfill({status:200,contentType:'text/event-stream',body:'data: {"id":"chatcmpl-test","choices":[{"delta":{"content":"Hello from the mocked stream."}}]}\n\ndata: {"id":"chatcmpl-test","choices":[{"delta":{},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n'}))
  await page.route('**/v1/tasks',route=>route.fulfill({status:202,json:{id:'task-1',status:'queued',profile:'chat-fast'}}))
  await page.route('**/v1/tasks/task-1/events',route=>route.fulfill({status:200,contentType:'text/event-stream',body:'event: attempt_started\ndata: {"engine":"codex","model":"gpt-5-codex","account_id":"acct-codex"}\n\nevent: usage\ndata: {"input_tokens":4,"output_tokens":61}\n\nevent: succeeded\ndata: {"text":"done"}\n\n'}))
  await page.route('**/v1/tasks/task-1',route=>route.fulfill({json:{id:'task-1',status:'succeeded',duration_ms:850,result:{text:'done',usage:{input_tokens:4,output_tokens:61}}}}))
  return rows
}
async function open(page:Page,route='/console/') { await mockApi(page); await page.goto(route); await expect(page.getByRole('heading',{level:1}).first()).toBeVisible() }

test('Accounts connect follows the official device-code flow',async({page})=>{
  const rows=await mockApi(page); await page.goto('/console/accounts'); await page.getByRole('button',{name:'Connect account'}).click(); await page.getByLabel('Account name').fill('Work Codex'); await page.getByRole('button',{name:'Continue to sign-in'}).click(); await expect(page.getByRole('heading',{name:'Authenticate account'})).toBeVisible(); await expect(page.getByText('ABCD-EFGH')).toBeVisible(); await expect(page.getByRole('heading',{name:'Connection ready'})).toBeVisible({timeout:5000}); await page.getByRole('button',{name:'Test and finish'}).click(); await expect(page.getByRole('row').filter({hasText:'Work Codex'})).toBeVisible(); expect(rows.some(a=>a.name==='Work Codex')).toBeTruthy()
})

test('Profile editing keeps ordered targets and saves the change',async({page})=>{
  let saved:any
  await mockApi(page); await page.route('**/admin/v1/profiles/prof-chat',async route=>{if(route.request().method()==='PUT'){saved=route.request().postDataJSON();await route.fulfill({json:{...profileRows[0],...saved}})}else await route.fulfill({json:profileRows[0]})})
  await page.goto('/console/profiles'); await page.getByRole('button',{name:'Edit'}).click(); await page.getByRole('button',{name:'Move target down'}).first().click(); await page.getByRole('button',{name:'Save profile'}).click(); await expect.poll(()=>saved?.targets?.[0]?.engine).toBe('claude_code'); await expect(page.getByText('Profile saved')).toBeVisible()
})

test('Profile editor selects a discovered model, effort and Fast speed',async({page})=>{
  let saved:any
  await mockApi(page)
  await page.route('**/admin/v1/models?engine=codex',route=>route.fulfill({json:[{model:'gpt-6-luna',label:'GPT-6-Luna',description:'Fast model',efforts:['low','medium','high'],default_effort:'medium',speeds:[{id:'priority',name:'Fast',description:'2x speed, increased usage'}],accounts:[{account_id:'acct-codex',account:'Personal Codex'}]}]}))
  await page.route('**/admin/v1/profiles/prof-chat',async route=>{if(route.request().method()==='PUT'){saved=route.request().postDataJSON();await route.fulfill({json:{...profileRows[0],...saved}})}else await route.fulfill({json:profileRows[0]})})
  await page.goto('/console/profiles');await page.getByRole('button',{name:'Edit'}).click()
  await page.getByRole('combobox',{name:'Model',exact:true}).click();await expect(page.getByRole('option',{name:/GPT-6-Luna/})).toBeVisible();await page.getByRole('option',{name:/GPT-6-Luna/}).click()
  await page.getByRole('combobox',{name:'Model effort'}).click();await page.getByRole('option',{name:'high'}).click()
  await page.getByRole('combobox',{name:'Model speed'}).click();await page.getByRole('option',{name:/Fast · 2x speed/}).click()
  await page.getByRole('button',{name:'Save profile'}).click()
  await expect.poll(()=>saved?.targets?.[0]).toMatchObject({model:'gpt-6-luna',effort:'high',speed:'fast'})
})

test('Playground streams chat output with the selected profile',async({page})=>{
  await open(page,'/console/playground'); await page.getByLabel('Application identity').click(); await page.getByRole('option',{name:'Console demo'}).click(); await page.getByLabel('Application key').fill('gwk_test_key'); await page.getByLabel('Prompt').fill('Say hello'); await expect(page.getByRole('button',{name:'Run request'})).toBeEnabled(); await page.getByRole('button',{name:'Run request'}).click(); await expect(page.getByText('Hello from the mocked stream.')).toBeVisible()
})


test('Playground inspector reports task engine, account, tokens, and timing',async({page})=>{
 await open(page,'/console/playground'); await page.getByLabel('Application identity').click(); await page.getByRole('option',{name:'Console demo'}).click(); await page.getByLabel('Application key').fill('gwk_test_key'); await page.getByRole('button',{name:'Agent task'}).click(); await page.getByLabel('Prompt').fill('Inspect this task'); await page.getByRole('button',{name:'Submit task'}).click(); await expect(page.getByText('Attempt started · Codex · gpt-5-codex · Personal Codex')).toBeVisible(); await expect(page.getByText('Usage · 4 in / 61 out')).toBeVisible(); await expect(page.locator('.inspector')).toContainText('Codex'); await expect(page.locator('.inspector')).toContainText('Personal Codex'); await expect(page.locator('.inspector')).toContainText('4'); await expect(page.locator('.inspector')).toContainText('61'); await expect(page.locator('.inspector')).toContainText('850 ms')
})

test('captures representative screens in light and dark themes',async({page})=>{
  await mkdir(root,{recursive:true})
  const screens=[['overview','/console/'],['accounts','/console/accounts'],['account-detail','/console/accounts/acct-codex'],['profiles','/console/profiles'],['playground','/console/playground'],['services','/console/services'],['applications','/console/applications'],['activity','/console/activity'],['usage','/console/usage'],['settings','/console/settings'],['setup','/console/setup']] as const
 await mockApi(page); await page.goto('/console/')
 for(const theme of ['light','dark']) for(const [name,url] of screens){ await page.evaluate(t=>localStorage.setItem('gateway.theme',t),theme); await page.goto(url); await expect(page.getByRole('heading',{level:1}).first()).toBeVisible(); if(name==='services') await expect(page.getByText('System status is unavailable')).toBeVisible(); else await page.waitForTimeout(250); await page.screenshot({path:path.join(root,`${name}-${theme}.png`),fullPage:true}) }
})

test('Applications key creation reveals the full key once',async({page})=>{
 await mockApi(page);await page.goto('/console/applications');await page.getByRole('tab',{name:'API keys'}).click();await page.getByRole('button',{name:'Create key'}).click();await expect(page.getByText('gwk_demo_once')).toBeVisible();await page.reload();await page.getByRole('tab',{name:'API keys'}).click();await expect(page.getByText('gwk_demo_once')).toHaveCount(0);await expect(page.getByText('gwk_demo••••••••')).toBeVisible()
})

test('Activity opens the full request, timeline, and response trace',async({page})=>{
 let filtered=''
 await mockApi(page);await page.route('**/admin/v1/tasks?*',route=>{filtered=new URL(route.request().url()).searchParams.get('status')||'';return route.fulfill({json:{data:[adminTask],limit:50,offset:0}})})
 await page.goto('/console/activity');await page.getByRole('tab',{name:'Agent tasks'}).click();await page.getByRole('combobox',{name:'Status filter'}).click();await page.getByRole('option',{name:'Succeeded'}).click();await expect.poll(()=>filtered).toBe('succeeded');await page.getByRole('row').filter({hasText:'Console demo'}).click();await expect(page.getByRole('heading',{name:'Activity details'})).toBeVisible();await expect(page.getByRole('heading',{name:'Request'})).toBeVisible();await expect(page.getByText('Explain this request')).toBeVisible();await expect(page.getByRole('heading',{name:'Timeline'})).toBeVisible();await expect(page.getByText('Attempt 1 started · Codex · gpt-6.2-sol · Personal Codex')).toBeVisible();await expect(page.getByRole('heading',{name:'Response'})).toBeVisible();await expect(page.locator('.trace-answer').getByText('The final answer is')).toBeVisible()
})

test('Setup wizard completes a mocked first-run path',async({page})=>{
 await mockApi(page);await page.route('**/admin/v1/system',route=>route.fulfill({json:{services:[],engines:[],worker:{online:true}}}));await page.goto('/console/setup');await page.getByRole('button',{name:'Begin'}).click();await page.getByRole('button',{name:'Check token'}).click();await expect(page.getByText('Token accepted')).toBeVisible();await page.getByRole('button',{name:'Skip'}).click();await page.getByRole('button',{name:'Check again'}).click();await page.getByRole('button',{name:'Skip'}).click();await page.getByRole('button',{name:'Skip'}).click();await page.getByRole('button',{name:'Skip'}).click();await page.getByRole('button',{name:'Skip'}).click();await page.getByRole('button',{name:'Create application and key'}).click();await expect(page.getByText('gwk_demo_once')).toBeVisible();await page.getByRole('button',{name:'Finish'}).click();await expect(page.getByRole('heading',{name:'First-run setup'})).toBeVisible()
})
