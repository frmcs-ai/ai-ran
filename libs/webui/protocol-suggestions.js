/* Suggestions describe configured/observed evidence, never capture defaults. */
(function () {
 'use strict';
 const token=/^[a-zA-Z_][a-zA-Z0-9_.-]*$/;
 function scopedPresets(catalog,policy,bindings,component,stream=''){
  const protocols=new Set(),interfaces=new Set();
  for(const binding of bindings||[]){
   if(binding.component!==component||(stream&&binding.stream!==stream))continue;
   // A valid topology binding still needs a stream present in the owner policy.
   if(!(policy?.streams||[]).some(s=>s.name===binding.stream))continue;
   interfaces.add(binding.interface);
   for(const protocol of catalog.interfaces[binding.interface]||[])protocols.add(protocol);
  }
  for(const s of policy?.streams||[]){
   if(stream&&s.name!==stream)continue;
   for(const name of s.dissectors||[]){const d=(policy.dissectors||[]).find(d=>d.name===name);if(d&&token.test(d.protocol))protocols.add(d.protocol);}
   for(const protocol of s.display_protocols||[])if(token.test(protocol))protocols.add(protocol);
  }
  const presets=catalog.presets.map(p=>({...p,protocols:p.protocols.filter(v=>protocols.has(v))})).filter(p=>p.protocols.length);
  const covered=new Set(presets.flatMap(p=>p.protocols));
  for(const protocol of protocols)if(!covered.has(protocol))presets.push({id:protocol,label:protocol,protocols:[protocol]});
  return {presets,interfaces:[...interfaces]};
 }
 function observedTokens(packets){
  const names=new Set();for(const p of packets){
   for(const name of p.protocols||[])if(token.test(name))names.add(name);
   for(const name of Object.keys(p.fields||{}))if(token.test(name)&&name.includes('.')&&!name.endsWith('_raw'))names.add(name);
  }return [...names].sort();
 }
 function expressionSuggestions(value,options){
  // Complete an operand/presence field, not inside quoted values or numbers.
  // The result is a full expression so shared Tab/Right-Arrow acceptance keeps
  // every already typed operator and operand intact.
  if(/["']/.test(value))return [];
  const match=/^(.*?)([a-zA-Z_][a-zA-Z0-9_.-]*)?$/.exec(value);if(!match)return [];
  const prefix=match[1],partial=match[2]||'';
  if(prefix.trim()&&!/(?:\|\||&&|\b(?:and|or|not)\b|!|\()\s*$/.test(prefix))return [];
  const seen=new Set();return options.filter(o=>token.test(o.value)&&o.value.toLowerCase().startsWith(partial.toLowerCase())&&!seen.has(o.value)&&seen.add(o.value)).map(o=>({value:prefix+o.value,label:o.label||o.value}));
 }
 function renderList(doc,list,items){
  // No innerHTML and no invented field/UE values. A DOM signature avoids
  // disturbing an open completion popup on unchanged polling responses.
  const signature=JSON.stringify(items);if(list.dataset.signature===signature)return;
  list.dataset.signature=signature;list.replaceChildren(...items.map(item=>{const o=doc.createElement('option');o.value=item.value;o.label=item.label||item.value;return o;}));
 }
 const api={scopedPresets,observedTokens,expressionSuggestions,renderList};
 if(typeof module!=='undefined'&&module.exports){module.exports=api;return;}
 window.MMTProtocolSuggestions=api;
})();
