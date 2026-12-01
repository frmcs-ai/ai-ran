/* Source-owned storage; no optimistic deletion, inferred paths or policy changes. */
(() => {
 'use strict';
 const $=id=>document.getElementById(id);let state,csrf='',busy=false,after='',active,pending;
 const el=(tag,text)=>{const n=document.createElement(tag);if(text!==undefined)n.textContent=text;return n;};
 function feedback(text,error=false){$('feedback').textContent=text;$('feedback').className=error?'error':'ok';}
 async function request(path,options){const r=await fetch(path,{credentials:'same-origin',cache:'no-store',...options});if(!r.ok)throw new Error(await r.text());return r.json();}
 function buttons(){for(const b of document.querySelectorAll('button'))b.disabled=busy;const enabled=!busy&&csrf&&state;$('clear').disabled=!enabled;$('archive').disabled=!enabled||!active;$('first').hidden=!after;$('next').hidden=!after&&!state?.files.next;$('next').disabled=busy||!state?.files.next;for(const b of document.querySelectorAll('[data-file-action]'))b.disabled=!enabled;}
 function render(){
  $('title').textContent=`${state.instance} · Application logs`;
  $('identity').textContent=`${state.entries} buffered records`;
  $('source-details').textContent=`${state.role} · snapshot sequence ${state.through} · storage revision ${state.revision}`;
  $('path').textContent=state.file_enabled?`Owned active file: ${state.files.path}`:'Disk logging is disabled in this component configuration.';active=state.file_enabled?state.files.active:null;
  $('files').replaceChildren();for(const f of state.files.files){const row=el('tr'),action=el('td');action.style.display='flex';action.style.gap='6px';if(f.active){action.textContent='Protected';}else{if(f.kind!=='recovery'){const b=el('button','Delete');b.type='button';b.dataset.fileAction='delete';b.title='Move to recovery storage (no disk space reclaimed)';b.addEventListener('click',()=>apply('delete-file',f));action.append(b);}const purge=el('button','Delete permanently');purge.type='button';purge.dataset.fileAction='purge';purge.title='Erase and reclaim disk space; cannot be undone';purge.addEventListener('click',()=>apply('purge-file',f));action.append(purge);}const stateText=f.active?'Writing':f.kind==='recovery'?'Recoverable (deleted)':f.kind==='archive'?'Archived':'Stored';row.append(el('td',f.name),el('td',`${f.bytes} bytes`),el('td',f.modified),el('td',stateText),action);$('files').append(row);}
  if(!state.files.files.length){const row=el('tr'),cell=el('td','No files on this page.');cell.colSpan=5;row.append(cell);$('files').append(row);}
  $('audit').replaceChildren();for(const a of state.audit){const row=el('tr');row.append(el('td',a.at),el('td',a.operator),el('td',`${a.mode} · ${a.status}`),el('td',`${a.reason}${a.receipt?' · '+a.receipt:''}${a.error?' · '+a.error:''}`));$('audit').append(row);}
 }
 async function load(){busy=true;buttons();try{state=await request('state?limit=100&after='+encodeURIComponent(after));try{csrf=(await request('../api/v1/operation-token')).csrf;$('lease').textContent='Editing authorized';}catch{csrf='';$('lease').replaceChildren(el('span','Read-only · '));const a=el('a','Authorize changes');a.href='../';$('lease').append(a);}render();feedback('Updated');}catch(e){state=null;csrf='';active=null;feedback(`Storage unavailable; controls disabled. ${e.message}`,true);}finally{busy=false;buttons();}}
 async function apply(action,file){
  if(busy||!state||!csrf)return;
  const description=action==='clear-buffer'?`Clear ALL layers/UEs in ${state.instance}'s live buffer through sequence ${state.through}? Disk logs are untouched.`:action==='archive-current'?`Archive ${state.files.path} and clear the reviewed live buffer for ${state.instance}? Recording continues in a fresh file.`:action==='purge-file'?`PERMANENTLY erase ${file.name} (${file.bytes} bytes) from ${state.instance}? Disk space is reclaimed and there is no recovery; only the audit record remains.`:`Delete ${file.name} (${file.bytes} bytes) from ${state.instance}'s retained logs? It will move to recovery storage, not be permanently erased.`;
  const target=action==='archive-current'?active:file;
  pending={instance:state.instance,process:state.process,revision:state.revision,through:state.through,action,file:target?.name||'',version:target?.version||'',confirm:true};
  $('confirmation-description').textContent=description;$('confirmation-error').textContent='';$('confirmation').showModal();$('reason').focus();
 }
 async function confirmAction(){
  if(busy||!pending||!csrf)return;const reason=$('reason').value.trim();if(!reason){$('confirmation-error').textContent='A reason is required.';$('reason').focus();return;}
  const body={...pending,reason},action=body.action;pending=null;$('confirmation').close();busy=true;buttons();feedback('Waiting for source acknowledgment…');
  try{const result=await request('apply',{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':csrf},body:JSON.stringify(body)});after='';await load();feedback(`Source acknowledged ${action}.${result.cleared!==undefined?' Removed '+result.cleared+' buffered records.':''}${result.receipt?(action==='purge-file'?' Result: ':' Recovery/archive location: ')+result.receipt:''}`);}
  catch(e){state=null;csrf='';feedback(`No successful acknowledgment: ${e.message}\nRefresh actual source state before retrying.`,true);}
  finally{busy=false;buttons();}
 }
 $('confirm-action').addEventListener('click',confirmAction);$('cancel-action').addEventListener('click',()=>{pending=null;$('confirmation').close();});$('confirmation').addEventListener('cancel',()=>{pending=null;});
 $('refresh').addEventListener('click',load);$('first').addEventListener('click',()=>{after='';load();});$('next').addEventListener('click',()=>{after=state.files.next;load();});$('clear').addEventListener('click',()=>apply('clear-buffer'));$('archive').addEventListener('click',()=>apply('archive-current'));load();
})();
