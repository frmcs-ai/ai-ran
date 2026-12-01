const {test}=require('node:test'),assert=require('node:assert/strict'),{readFileSync}=require('node:fs'),vm=require('node:vm');
class Element{
 constructor(tag){this.tagName=tag;this.children=[];this.dataset={};this.listeners={};this.value='';}
 append(...nodes){this.children.push(...nodes);}replaceChildren(...nodes){this.children=nodes;}
 addEventListener(name,fn){this.listeners[name]=fn;}focus(){this.focused=true;}
 showModal(){this.open=true;}close(){this.open=false;}
 querySelectorAll(selector){return this.children.flatMap(n=>[...(selector==='[data-delete]'?'delete'in n.dataset:n.tagName===selector)?[n]:[],...n.querySelectorAll(selector)]);}
}
async function page({lease=true,confirm=true,fail=false}={}){
 const root=new Element('main'),ids={},writes=[],confirmations=[];
 for(const id of ['title','feedback','identity','source-details','lease','reason','path','files','audit','refresh','first','next','clear','archive','confirmation','confirmation-description','confirmation-error','confirm-action','cancel-action']){ids[id]=new Element(['refresh','first','next','clear','archive','confirm-action','cancel-action'].includes(id)?'button':'div');root.append(ids[id]);}
 const active={name:'du.log',bytes:42,modified:'now',active:true,version:'active-0'};
 const state={instance:'du-1',role:'o-du',process:'pid-token',revision:3,through:10,entries:5,file_enabled:true,files:{path:'/logs/du.log',active,files:[active,{name:'du.log.1',bytes:20,modified:'before',active:false,version:'closed-version'}],next:''},audit:[]};
 const scope={document:{getElementById:id=>ids[id],createElement:tag=>new Element(tag),querySelectorAll:s=>root.querySelectorAll(s)},confirm:text=>{confirmations.push(text);return confirm;},fetch:async(path,options)=>{
  if(path.endsWith('operation-token'))return {ok:lease,text:async()=>'lease required',json:async()=>({csrf:'test-csrf'})};
  if(options?.method==='POST'){writes.push(JSON.parse(options.body));assert.equal(options.headers['X-CSRF-Token'],'test-csrf');return{ok:!fail,text:async()=>'file changed',json:async()=>({cleared:5,receipt:'recovery/test'})};}
  return{ok:true,json:async()=>state};
 }};
 vm.runInNewContext(readFileSync(__dirname+'/log_storage.js','utf8'),scope);await new Promise(r=>setImmediate(r));
 return{ids,root,state,writes,confirmations,click:async(id)=>ids[id].listeners.click()};
}
test('active file is protected; closed files have Delete and no innerHTML',async()=>{const p=await page();assert.equal(p.root.querySelectorAll('[data-delete]').length,1);assert.equal(p.ids.clear.disabled,false);assert.equal(p.ids.archive.disabled,false);assert.ok(!readFileSync(__dirname+'/log_storage.js','utf8').includes('innerHTML'));});
test('missing lease and cancelled confirmation cannot mutate storage',async()=>{const p=await page({lease:false});await p.click('clear');assert.equal(p.ids.clear.disabled,true);assert.equal(p.writes.length,0);const q=await page();q.ids.reason.value='reason';await q.click('clear');assert.equal(q.ids.confirmation.open,true);await q.click('cancel-action');await q.click('confirm-action');assert.equal(q.writes.length,0);assert.equal(q.ids.confirmation.open,false);});
test('clear requires reason and exact process/revision/watermark, never view filters',async()=>{const p=await page();await p.click('clear');await p.click('confirm-action');assert.equal(p.writes.length,0);assert.match(p.ids['confirmation-error'].textContent,/reason/);p.ids.reason.value='reviewed';await p.click('confirm-action');assert.deepEqual(p.writes[0],{instance:'du-1',process:'pid-token',revision:3,through:10,action:'clear-buffer',file:'',version:'',reason:'reviewed',confirm:true});assert.match(p.ids['confirmation-description'].textContent,/ALL layers\/UEs/);});
test('delete sends selected closed-file identity and failure disables further writes',async()=>{const p=await page({fail:true});p.ids.reason.value='test';await p.root.querySelectorAll('[data-delete]')[0].listeners.click();assert.equal(p.writes.length,0);await p.click('confirm-action');assert.equal(p.writes[0].file,'du.log.1');assert.equal(p.writes[0].version,'closed-version');assert.equal(p.ids.clear.disabled,true);assert.match(p.ids.feedback.textContent,/Refresh actual source state/);});
test('archive references actual active generation',async()=>{const p=await page();p.ids.reason.value='new run';await p.click('archive');await p.click('confirm-action');assert.equal(p.writes[0].action,'archive-current');assert.equal(p.writes[0].file,'du.log');assert.equal(p.writes[0].version,'active-0');});
