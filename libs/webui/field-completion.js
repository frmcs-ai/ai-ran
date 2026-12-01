/* Shared suggestion acceptance. No inferred defaults, submission or persistence. */
(() => {
 'use strict';
 const selector='input[list],input[data-completion-list],[data-complete-placeholder],[data-complete-value]';
 function editable(field){return field&&!field.disabled&&!field.readOnly&&(field.tagName==='TEXTAREA'||field.tagName==='INPUT'&&['text','search','url','email','tel','number'].includes(field.type));}
 function atEnd(field){return field.selectionStart===null?field.value==='':field.selectionStart===field.selectionEnd&&field.selectionEnd===field.value.length;}
 function candidates(value,options,example=''){
  const seen=new Set(),prefix=value.toLocaleLowerCase();
  return [...options,...(example?[{value:example,label:'Example'}]:[])].filter(o=>{
   if(o.disabled||typeof o.value!=='string'||!o.value||o.value===value||!o.value.toLocaleLowerCase().startsWith(prefix)||seen.has(o.value))return false;
   seen.add(o.value);return true;
  });
 }
 function acceptKey(event,field,available){return available&&editable(field)&&atEnd(field)&&!event.defaultPrevented&&!event.isComposing&&event.keyCode!==229&&!event.shiftKey&&!event.ctrlKey&&!event.altKey&&!event.metaKey&&(event.key==='Tab'||event.key==='ArrowRight');}
 function install(doc){
  if(doc.documentElement.dataset.mmtCompletionInstalled)return;
  doc.documentElement.dataset.mmtCompletionInstalled='true';
  const win=doc.defaultView,prepared=new WeakSet();let active=null,choices=[],index=0,dismissed=null,sequence=0;
  const css=doc.createElement('style');css.textContent='.mmt-completion{position:fixed;z-index:11000;max-height:16rem;overflow:auto;box-sizing:border-box;background:var(--bs-body-bg,#202529);color:var(--bs-body-color,#e1e9ef);border:1px solid #6b899e;border-radius:4px;box-shadow:0 4px 14px #0005;font:13px system-ui,sans-serif;padding:.25rem}.mmt-completion[hidden]{display:none}.mmt-completion-hint{font-size:11px;color:var(--bs-secondary-color,#afbecb);padding:.25rem .4rem}.mmt-completion [role=option]{padding:.35rem .4rem;cursor:pointer;overflow-wrap:anywhere;white-space:pre-wrap;font-family:ui-monospace,monospace}.mmt-completion [aria-selected=true]{background:#164568;color:#fff}';doc.head.append(css);
  const popup=doc.createElement('div');popup.className='mmt-completion';popup.hidden=true;
  const hint=doc.createElement('div');hint.className='mmt-completion-hint';hint.id='mmt-completion-help';hint.textContent='Tab / → fill suggestion · ↑ / ↓ choose · Esc dismiss';
  const list=doc.createElement('div');list.id='mmt-completion-options';list.setAttribute('role','listbox');list.setAttribute('aria-label','Field suggestions');popup.append(hint,list);doc.body.append(popup);
  function prepare(root){
   const fields=[...(root.matches?.(selector)?[root]:[]),...(root.querySelectorAll?.(selector)||[])];
   for(const f of fields){if(prepared.has(f)||!editable(f))continue;prepared.add(f);
    if(f.hasAttribute('list')){f.dataset.completionList=f.getAttribute('list');f.removeAttribute('list');}
    f.setAttribute('aria-autocomplete','list');f.setAttribute('aria-expanded','false');f.setAttribute('aria-controls',list.id);f.setAttribute('role','combobox');
    if(!f.id)f.id='mmt-completion-field-'+(++sequence);
   }
  }
  function position(){if(!active||popup.hidden)return;const r=active.getBoundingClientRect();popup.style.width=Math.min(Math.max(r.width,260),win.innerWidth-16)+'px';popup.style.left=Math.max(8,Math.min(r.left,win.innerWidth-popup.offsetWidth-8))+'px';popup.style.top=(r.bottom+popup.offsetHeight+8<=win.innerHeight?r.bottom+3:Math.max(8,r.top-popup.offsetHeight-3))+'px';}
  function hide(){popup.hidden=true;choices=[];if(active){active.setAttribute('aria-expanded','false');active.removeAttribute('aria-activedescendant');}}
  function accept(){if(!active||!choices[index]||!editable(active)||!atEnd(active))return;
   const field=active,value=choices[index].value,previous=field.value;field.value=value;
   // Invalid number/email types can sanitize an assignment. Never emit a
   // misleading acceptance or submit an empty replacement.
   if(field.value!==value){field.value=previous;hide();return;}
   if(field.setSelectionRange&&field.selectionStart!==null)field.setSelectionRange(value.length,value.length);
   dismissed=value;hide();field.dispatchEvent(new win.Event('input',{bubbles:true}));field.dispatchEvent(new win.Event('change',{bubbles:true}));dismissed=value;hide();
  }
  function render(){
   if(!active||doc.activeElement!==active||!editable(active)||!atEnd(active)||dismissed===active.value){hide();return;}
   const previous=choices[index]?.value,source=doc.getElementById(active.dataset.completionList||'');
   const options=[...(source?.options||[])].map(o=>({value:o.value,label:o.label,disabled:o.disabled}));
   const example=active.hasAttribute('data-complete-value')?active.dataset.completeValue:active.hasAttribute('data-complete-placeholder')?active.getAttribute('placeholder'):'';
   choices=candidates(active.value,options,example).slice(0,8);index=Math.max(0,choices.findIndex(c=>c.value===previous));
   list.replaceChildren();if(!choices.length){hide();return;}
   for(const [n,c] of choices.entries()){const option=doc.createElement('div');option.id='mmt-completion-option-'+n;option.setAttribute('role','option');option.setAttribute('aria-selected',String(n===index));option.textContent=c.value;option.title=c.label||c.value;option.onmousedown=e=>e.preventDefault();option.onclick=()=>{index=n;accept();};list.append(option);}
   popup.hidden=false;active.setAttribute('aria-expanded','true');active.setAttribute('aria-activedescendant','mmt-completion-option-'+index);position();
  }
  doc.addEventListener('focusin',e=>{hide();prepare(e.target);active=prepared.has(e.target)?e.target:null;dismissed=null;index=0;render();});
  doc.addEventListener('focusout',e=>{if(e.target===active)hide();});
  doc.addEventListener('input',e=>{if(e.target===active&&e.isTrusted){dismissed=null;index=0;}if(e.target===active)render();});
  doc.addEventListener('click',e=>{if(e.target===active)render();});
  doc.addEventListener('keydown',e=>{
   if(e.target!==active)return;
   if(e.isComposing||e.keyCode===229)return;
   if(e.key==='Escape'&&!popup.hidden){e.preventDefault();dismissed=active.value;hide();return;}
   if(['ArrowDown','ArrowUp'].includes(e.key)&&!e.altKey&&!e.ctrlKey&&!e.metaKey&&!e.shiftKey&&editable(active)&&atEnd(active)){
    if(popup.hidden){dismissed=null;render();}else if(choices.length){index=(index+(e.key==='ArrowDown'?1:-1)+choices.length)%choices.length;for(const [n,node] of [...list.children].entries())node.setAttribute('aria-selected',String(n===index));active.setAttribute('aria-activedescendant','mmt-completion-option-'+index);}
    if(!popup.hidden)e.preventDefault();return;
   }
   if(acceptKey(e,active,!popup.hidden&&choices.length>0)){e.preventDefault();accept();}
  });
  doc.addEventListener('keyup',e=>{if(e.target===active&&['ArrowLeft','Home','End'].includes(e.key))render();});
  win.addEventListener('resize',position);doc.addEventListener('scroll',position,true);
  new win.MutationObserver(records=>{
   let changed=false;
   for(const record of records){for(const node of record.addedNodes)if(node.nodeType===1&&!popup.contains(node))prepare(node);if(record.target.closest?.('datalist')||[...record.addedNodes].some(n=>n.tagName==='DATALIST'))changed=true;}
   if(changed&&active)render();
  }).observe(doc.body,{childList:true,subtree:true,attributes:true,attributeFilter:['value','disabled','label']});
  prepare(doc);return {candidates,hide};
 }
 if(typeof module!=='undefined'&&module.exports){module.exports={candidates,atEnd,acceptKey,editable,install};return;}
 if(document.readyState==='loading')document.addEventListener('DOMContentLoaded',()=>install(document),{once:true});else install(document);
})();
