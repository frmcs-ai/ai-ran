/* Copyright (c) 2026 MakeMyTechnology. All rights reserved. */
(function () {
 "use strict";
 function normalizeIdentity(value) { const v=String(value).trim().toLowerCase(); if (/^(0x[0-9a-f]+|[0-9]+)$/.test(v)) {try{return BigInt(v).toString();}catch{}} return v; }
 function hasProtocol(packet,protocol) {
  // Nested decoder fields count; an opaque f1ap.RRCContainer or a log mentioning
  // RRC does not. Match complete dissector names, never substring guesses.
  return packet.protocols.includes(protocol)||Object.keys(packet.fields).some(key=>!key.endsWith("_raw")&&(key===protocol||key.startsWith(protocol+".")));
 }
 function protocolOptions(presets,packets,selected,previous) {
  const options=presets.map(p=>({...p}));const covered=new Set(presets.flatMap(p=>p.protocols));
  for(const protocol of [...new Set(packets.flatMap(p=>p.protocols))].sort()){
   if(!covered.has(protocol)&&!options.some(o=>o.id===protocol))options.push({id:protocol,label:protocol,protocols:[protocol]});
  }
  // A refresh must never silently broaden an active filter to All protocols.
  if(selected&&!options.some(o=>o.id===selected))options.push({id:selected,label:(previous?.label||selected).replace(/ · active filter outside suggestions$/,"")+" · active filter outside suggestions",protocols:previous?.protocols||[selected]});
  return options.map(o=>({...o,count:packets.filter(p=>o.protocols.some(protocol=>hasProtocol(p,protocol))).length}));
 }
 function matches(packet,filter) {
  const protocols=filter.protocols||(filter.protocol?[filter.protocol]:[]);
  if(protocols.length&&!protocols.some(protocol=>hasProtocol(packet,protocol)))return false;
  if(filter.query && !JSON.stringify([packet.summary,packet.fields]).toLowerCase().includes(filter.query.toLowerCase())) return false;
  if(filter.identity) {const lists=filter.identityField?[packet.identities[filter.identityField]||[]]:Object.values(packet.identities);if(!lists.flat().some(v=>normalizeIdentity(v)===normalizeIdentity(filter.identity)))return false;}
  if(filter.from && compareEpoch(packet.epoch,filter.from)<0)return false;
  if(filter.to && compareEpoch(packet.epoch,filter.to)>0)return false;
  return true;
 }
 // The browser selects evidence; it never supplies MSC labels or endpoints.
 function evidenceSelection(packets) {const groups=new Map();for(const p of packets){if(!p.snapshot_id||!p.packet_id)throw new Error("Stored packet identity missing; refresh Messages");if(!groups.has(p.snapshot_id))groups.set(p.snapshot_id,[]);groups.get(p.snapshot_id).push(p.packet_id);}return [...groups].map(([snapshot_id,packet_ids])=>({snapshot_id,packet_ids}));}
 function compareEpoch(a,b) {const parse=v=>{const m=/^(-?)(\d+)(?:\.(\d+))?$/.exec(String(v));if(!m)return null;return {negative:m[1]==="-",whole:BigInt(m[2]),fraction:m[3]||""};};const x=parse(a),y=parse(b);if(!x||!y)return String(a).localeCompare(String(b));const size=Math.max(x.fraction.length,y.fraction.length);const scale=10n**BigInt(size);const value=n=>(n.negative?-1n:1n)*(n.whole*scale+BigInt(n.fraction.padEnd(size,"0")||"0"));const l=value(x),r=value(y);return l<r?-1:l>r?1:0;}
 function recordingKey(ref){return ref.component+"/"+ref.stream;}
 function scopeCatalog(sessions,selected,gnb){
  // A shared RIC run label is not a packet-level gNB attribution. The explicit
  // connection filter is enforced by the server for that observation point.
  const scoped=sessions.filter(s=>selected.shared||!gnb||s.gnb_id===gnb);
  return {sessions:scoped,files:scoped.flatMap(s=>s.files.filter(f=>!selected.stream||f.stream===selected.stream).map(f=>({...f,run:s.run_id,gnb:s.gnb_id,policy:s.config_sha256})))};
 }
 function scopedPackets(windows,connection,recording=""){
  return [...windows.values()].flatMap(w=>w.packets).filter(p=>(p.connection_id||"")===connection&&(!recording||recordingKey(p)===recording));
 }
 function captureControlModel(policy,session,selected,gnb){
  const supported=policy?.control_schema==="mmt.capture-control/v2";
  const open=!!session&&!session.ended_at&&["running","idle","degraded","starting","stopping"].includes(session.status);
  const blocked=!supported||!policy?.enabled||session?.status==="unavailable"||(open&&!!gnb&&session.gnb_id!==gnb);
  const rows=(policy?.streams||[]).filter(s=>!selected.stream||s.name===selected.stream).map(stream=>{
   const current=open?(session.streams||[]).find(s=>s.name===stream.name):null;
   const state=current?.status||"idle",running=state==="running",changing=["starting","stopping"].includes(state);
   return {name:stream.name,state,error:current?.error||"",generation:current?.generation||0,enable:!blocked&&!running&&!changing,disable:!blocked&&running};
  });
  return {supported,open,blocked,rows,allEnable:!blocked&&(!open||!(session.streams||[]).some(s=>["running","starting","stopping"].includes(s.status))),close:!blocked&&open};
 }
 function captureControlPayload(action,scope,stream,run,gnb,revision){
  if(!["start","stop"].includes(action)||!["source","streams"].includes(scope)||!run||!gnb||!Number.isSafeInteger(revision)||revision<0)throw new Error("Select an explicit capture action, run, gNB scope and current revision");
  if((scope==="streams"&&!stream)||(scope==="source"&&stream))throw new Error("Capture scope and stream selection disagree");
  const body=new URLSearchParams({scope,run_id:run,gnb_id:gnb,revision:String(revision)});
  if(scope==="streams")body.append("stream",stream);
  if(action==="stop")body.set("status","aborted");
  return body;
 }
 function packetRow(doc,packet,inspect) {
  const row=doc.createElement("tr");row.className="trace-packet-row";
  const cell=doc.createElement("td");cell.className="trace-inspect-col";
  const button=doc.createElement("button");button.type="button";button.className="trace-inspect";button.textContent="▸ Inspect";
  button.setAttribute("aria-label","Inspect frame "+packet.frame+" from "+packet.component);button.setAttribute("aria-haspopup","dialog");button.setAttribute("aria-controls","trace-detail");
  cell.append(button);row.append(cell);
  for(const value of [packet.epoch,packet.frame+" / "+packet.component,packet.protocols.join(" / "),packet.source+" → "+packet.destination,packet.summary,packet.decode_status]){
   const td=doc.createElement("td"),text=doc.createElement("span");text.className="trace-cell-text";text.textContent=value;td.append(text);td.title=value;row.append(td);
  }
  // A native button supplies keyboard activation; its click bubbles once to the
  // same row handler used by all cells. No double-open or hidden text-only action.
  row.onclick=()=>inspect(packet);
  return row;
 }
 function packetTree(doc,parent,value,selectField,depth=0) {
  if(!value||typeof value!=="object")return 0;
  let count=0;
  for(const [key,entry] of Object.entries(value)){
   if(key.endsWith("_raw"))continue;
   if(entry&&typeof entry==="object"){
    const group=doc.createElement("details");group.className="trace-tree-node";group.open=depth===0;
    const summary=doc.createElement("summary");summary.textContent=key;group.append(summary);
    packetTree(doc,group,entry,selectField,depth+1);parent.append(group);
   }else{
    const field=doc.createElement("button");field.type="button";field.className="trace-field";field.textContent=key+": "+String(entry);
    field.onclick=()=>selectField(key,value[key+"_raw"]);parent.append(field);
   }
   count++;
  }
  return count;
 }
 function captureInterfaceGroups(sessions,selectedStream="",activeRun="",policyStreams=[]){
  const active=sessions.find(s=>s.run_id===activeRun&&!s.ended_at);
  const names=new Set([...policyStreams.map(s=>s.name),...sessions.flatMap(s=>[...(s.streams||[]).map(x=>x.name),...(s.files||[]).map(f=>f.stream)])]);
  return [...names].filter(name=>!selectedStream||name===selectedStream).sort().map(name=>{
   const state=(active?.streams||[]).find(s=>s.name===name);
   const files=sessions.flatMap(session=>(session.files||[]).filter(file=>file.stream===name).map(file=>({session,file})));
   files.sort((a,b)=>Date.parse(b.file.modified_at)-Date.parse(a.file.modified_at)||b.file.modified_at.localeCompare(a.file.modified_at)||b.file.name.localeCompare(a.file.name)||a.session.run_id.localeCompare(b.session.run_id));
   // Only the owner's writer notification state identifies the current file.
   // Never choose a live file using mtime or the active generation prefix.
   const candidates=files.filter(item=>item.session.run_id===activeRun&&item.file.growing);
   const current=!state?.writer_error&&["running","stopping"].includes(state?.status)&&candidates.length===1&&candidates[0].file.name===state.current_file?candidates[0]:null;
   if(current){files.splice(files.indexOf(current),1);files.unshift(current);}
   const writerError=state?.writer_error||(candidates.length>1?"Conflicting writer records; refresh the capture owner":"");
   return {name,state,files,current,writerError};
  });
 }
 function formatCaptureBytes(bytes){if(bytes<1024)return bytes+" B";const power=Math.min(Math.floor(Math.log(bytes)/Math.log(1024)),3);return (bytes/1024**power).toFixed(1)+" "+["B","KiB","MiB","GiB"][power];}
 function captureDeletePayload(session,file){
  if(file.deletable!==true||!/^[a-f0-9]{64}$/.test(file.file_version||""))throw new Error(file.delete_blocked||"Deletion is unavailable; refresh the capture owner.");
  return new URLSearchParams({run_id:session.run_id,gnb_id:session.gnb_id,stream:file.stream,capture:file.name,file_version:file.file_version});
 }
 async function prepareCaptureDelete(session,file,io){
  captureDeletePayload(session,file);
  const token=await io.authorize();
  if(!token?.csrf)throw new Error("Component authorization returned no operation token; no deletion sent.");
  const sessions=await io.inspect();
  if(!Array.isArray(sessions))throw new Error("Invalid capture catalog; no deletion sent.");
  const current=sessions.find(s=>s.run_id===session.run_id&&s.gnb_id===session.gnb_id);
  if(!current)throw new Error("Recording run changed; close and select the file again.");
  const recorded=(current.files||[]).find(f=>f.stream===file.stream&&f.name===file.name);
  if(!recorded)throw new Error("File is no longer listed by its owner; close and refresh the library.");
  captureDeletePayload(current,recorded);
  if(recorded.file_version!==file.file_version)throw new Error("File changed since selection; close and review the current file before deleting.");
  return token;
 }
 async function deleteCaptureTransaction(session,file,io){
  const body=captureDeletePayload(session,file);
  const token=await prepareCaptureDelete(session,file,io);
  const receipt=await io.remove(body,token.csrf);
  if(!receipt||[...body].some(([key,value])=>receipt[key]!==value)||!receipt.recovery_id)throw new Error("Invalid deletion receipt. Outcome is unconfirmed; refresh the owner before retrying.");
  // A receipt and catalog verification are separate results. Never turn a
  // refresh outage into permission to retry an already completed mutation.
  try{
   const files=await io.refresh();
   if(files.some(f=>f.run===session.run_id&&f.stream===file.stream&&f.name===file.name))return {receipt,warning:"Owner returned a deletion receipt, but the file is still listed. Do not retry; reconcile the owner."};
   return {receipt};
  }catch(error){return {receipt,warning:"Owner confirmed deletion, but catalog refresh failed: "+error.message+". Displayed files may be stale; refresh, do not delete again."};}
 }
 function captureLibraryView(doc,sessions,selectedStream,actions,openState=new Map(),activeRun="",policyStreams=[],labels=new Map()){
  const el=(tag,text,cls)=>{const n=doc.createElement(tag);if(text!==undefined)n.textContent=text;if(cls)n.className=cls;return n;};
  const area=el("div",undefined,"capture-catalog");
  const groups=captureInterfaceGroups(sessions,selectedStream,activeRun,policyStreams);
  for(const group of groups){
    const section=el("details",undefined,"trace-session capture-interface"),gkey="stream/"+group.name;section.dataset.captureKey=gkey;section.open=openState.has(gkey)?openState.get(gkey):true;
    const heading=el("summary");heading.append(el("strong",labels.get(group.name)||group.name),el("span",group.state?.status==="running"?"Capture enabled":group.state?.status||"No active capture","capture-badge"),el("span",(group.current?"1 writing":"0 writing")+" · "+group.files.filter(item=>item.file.deletable).length+" deletable · "+group.files.length+" files · "+formatCaptureBytes(group.files.reduce((n,item)=>n+item.file.bytes,0))));section.append(heading);
    if(group.state?.error)section.append(el("p",group.state.error,"trace-error"));
    if(group.writerError)section.append(el("p",group.writerError,"trace-error"));
    const scroll=el("div",undefined,"capture-files-scroll"),table=el("table",undefined,"table table-sm capture-files"),head=el("thead"),tr=el("tr");
    for(const label of ["Capture file","Size","Last written (UTC)","File state","Actions"])tr.append(el("th",label));head.append(tr);table.append(head);const body=el("tbody");
    for(const item of group.files){const {session,file}=item;const row=el("tr"),name=el("td",file.name,"capture-filename"),size=el("td",formatCaptureBytes(file.bytes));name.title=file.name;size.title=file.bytes+" bytes";
     if(item===group.current)row.className="capture-latest";
     row.append(name,size,el("td",file.modified_at),el("td",item===group.current?"Writing · live file":file.deletable?"Stored":"State unconfirmed · deletion blocked"));
     const controls=el("td");const view=el("button","View","btn btn-sm btn-outline-info"),download=el("a","Download","btn btn-sm btn-outline-secondary"),del=el("button","Delete","btn btn-sm btn-outline-danger");
     view.type=del.type="button";view.disabled=!session.policy_matches;view.title=view.disabled?"Decoder policy changed":"Open packet messages";view.onclick=()=>actions.view(session,file);
     download.href=actions.download(session,file);download.setAttribute("aria-label","Download "+file.name+" · run "+session.run_id);
     del.disabled=actions.busy||file.deletable!==true||!file.file_version;del.title=file.delete_blocked||"Move this file to recoverable storage on its owner; no peer files affected";del.setAttribute("aria-label","Delete "+file.name+" · run "+session.run_id);del.onclick=()=>actions.delete(session,file);
     const details=el("details",undefined,"capture-file-details");details.dataset.captureKey="file/"+session.run_id+"/"+file.stream+"/"+file.name;details.open=openState.get(details.dataset.captureKey)||false;
     details.append(el("summary","Details"),el("p","Run: "+session.run_id+" · "+session.status+" · gNB "+session.gnb_id),el("p","Started: "+session.started_at+(session.ended_at?" · Ended: "+session.ended_at:"")),el("p",(session.policy_matches?"Policy matches: ":"Policy differs; decoding blocked (closed-file deletion is independent): ")+session.config_sha256));
     if(session.error)details.append(el("p",session.error,"trace-error"));
     if(file.delete_blocked)details.append(el("p",file.delete_blocked,"trace-error"));
     if(item===group.current)details.append(el("p","Current file reported by source-owned writer notifications. An open writer is not proof of incoming packets."));
     controls.append(view,download,del,details);row.append(controls);body.append(row);
    }
    if(!group.files.length){const row=el("tr"),cell=el("td","No recorded files for this stream.");cell.colSpan=5;row.append(cell);body.append(row);}
    table.append(body);scroll.append(table);section.append(scroll);area.append(section);
  }
  if(!groups.length)area.append(el("p","No configured capture interfaces or recorded files for this source."));return area;
 }
 if(typeof module!=="undefined"&&module.exports){module.exports={normalizeIdentity,matches,evidenceSelection,compareEpoch,packetRow,packetTree,hasProtocol,protocolOptions,recordingKey,scopeCatalog,scopedPackets,captureControlModel,captureControlPayload,captureInterfaceGroups,formatCaptureBytes,captureDeletePayload,prepareCaptureDelete,deleteCaptureTransaction,captureLibraryView};return;}
 const root=document.getElementById("protocol-workspace");if(!root)return;
 const $=id=>document.getElementById("trace-"+id);
 const state={files:[],windows:new Map(),selected:null,visible:[],policy:null,active:null,controlBusy:false,presets:[],catalog:{presets:[],interfaces:{}},generation:0,revision:0,busy:false,pending:false,svg:"",timer:null};
 const suggestions=window.MMTProtocolSuggestions;
 const element=(tag,text,cls)=>{const el=document.createElement(tag);if(text!==undefined)el.textContent=text;if(cls)el.className=cls;return el;};
 function status(text,error=false){$("status").textContent=text;$("status").classList.toggle("alert-warning",error);}
 function connection(){return $("connection").value;}
 function source(){const option=$("source").selectedOptions[0];return {path:option?.dataset.path||"",name:option?.dataset.name||"",evidencePath:option?.dataset.evidencePath||"",stream:option?.dataset.stream||"",scopeFilter:option?.dataset.filter||"",shared:option?.dataset.shared==="true",workspace:option?.dataset.workspace||"",connection:connection()};}
 function resetSource(){
  state.generation++;state.files=[];state.selected=null;state.policy=null;$("start").value="1";
  state.active=null;$("run").value="";$("run").readOnly=false;$("capture-controls").replaceChildren();$("start-capture").disabled=$("stop-capture").disabled=true;$("control-status").textContent="Loading capture control capabilities…";
  $("file").replaceChildren(new Option("Select a recorded file",""));$("sessions").replaceChildren();$("decoders").replaceChildren();$("probe-result").textContent="Not validated in this view.";
  delete $("sessions").dataset.signature;
  facets();
  const selected=source();$("owner-workspace").hidden=!selected.workspace;$("owner-workspace").href=selected.workspace+(connection()?"?connection="+encodeURIComponent(connection()):"");
  $("connection-note").textContent=connection()?$("connection").selectedOptions[0].textContent+". Configured investigation scope—not proof of an active association. Recorded by "+selected.name+" / "+selected.stream+". Server-enforced display scope: "+selected.scopeFilter+(selected.shared?". Shared service: capture/run labels do not isolate this gNB.":""):(root.dataset.overview==="true"?"Select a configured interface connection. Unassigned recordings remain accessible in component-local traces.":"Component-local recordings without connection attribution. Select a configured interface to narrow this view.");
 }
 function selectConnection(){
  state.windows.clear();$("source").replaceChildren();
  for(const option of $("source-options").content.querySelectorAll("option"))if(option.dataset.connection===connection()&&(!(root.dataset.overview==="true")||connection()))$("source").append(option.cloneNode(true));
  resetSource();facets();render();refresh();
 }
 async function request(path,options={}) {const response=await fetch(path,{cache:"no-store",credentials:"same-origin",...options});if(!response.ok){const error=new Error(await response.text());error.status=response.status;throw error;}return response;}
 function api(path,suffix,query={}) {return path+"capture/api/v1/"+suffix+"?"+new URLSearchParams(query);}
 function fileQuery(ref){return {run_id:ref.run,stream:ref.stream,capture:ref.name};}
 function download(text,name,type){const url=URL.createObjectURL(new Blob([text],{type}));const a=element("a");a.href=url;a.download=name;a.click();setTimeout(()=>URL.revokeObjectURL(url),0);}
 function chosen(){const index=$("file").value;return index===""?null:state.files[Number(index)];}
 function optionList(select,values,empty){const old=select.value;select.replaceChildren(new Option(empty,""));for(const value of [...new Set(values)].sort())select.add(new Option(value,value));if(values.includes(old))select.value=old;}
 function facets(){
  const packets=scopedPackets(state.windows,connection());const select=$("protocol"),old=select.value,previous=select.selectedOptions[0];
  const model=suggestionContext();state.presets=model.presets;
  select.replaceChildren(new Option("All protocols · "+packets.length,""));
  for(const preset of protocolOptions(state.presets,model.packets,old,previous?.dataset.protocols?{label:previous.dataset.label,protocols:JSON.parse(previous.dataset.protocols)}:null)){
   const option=new Option(preset.label+" · "+preset.count,preset.id);option.dataset.protocols=JSON.stringify(preset.protocols);option.dataset.label=preset.label;select.add(option);
  }
  select.value=old;optionList($("identity-field"),packets.flatMap(p=>Object.keys(p.identities)),"Any observed identity");
  optionList($("observation"),packets.map(recordingKey),"All loaded recording sources");
  renderSuggestions(model);
 }
 function suggestionContext(){
  const selected=source(),stream=chosen()?.stream||selected.stream;
  const bindings=[...$("source-options").content.querySelectorAll("option[data-interface]")].filter(o=>!connection()||o.dataset.connection===connection()).map(o=>({component:o.dataset.name,stream:o.dataset.stream,interface:o.dataset.interface}));
  const model=suggestions.scopedPresets(state.catalog,state.policy,bindings,selected.name,stream);
  const packets=scopedPackets(state.windows,connection()).filter(p=>p.component===selected.name&&(!stream||p.stream===stream));
  return {...model,packets,component:selected.name,stream};
 }
 function renderSuggestions(model=suggestionContext()){
  const configured=model.presets.flatMap(p=>p.protocols.map(value=>({value,label:p.label+" · configured scope"})));
  const observed=suggestions.observedTokens(model.packets).map(value=>({value,label:"Observed decoder protocol / field"}));
  suggestions.renderList(document,$("filter-suggestions"),suggestions.expressionSuggestions($("display-filter").value,[...configured,...observed]).slice(0,256));
  const fields=observed.filter(o=>o.value.includes('.'));
  const messages=[...new Set(model.packets.map(p=>p.summary).filter(Boolean))].map(value=>({value,label:"Observed message"}));
  suggestions.renderList(document,$("message-suggestions"),[...messages,...fields].slice(0,256));
  const identityField=$("identity-field").value;
  const values=model.packets.flatMap(p=>identityField?p.identities[identityField]||[]:Object.values(p.identities).flat());
  suggestions.renderList(document,$("identity-suggestions"),[...new Set(values)].map(value=>({value:String(value),label:identityField||"Observed identity"})).slice(0,256));
  const protocols=[...new Set(configured.map(p=>p.value))];
  $("suggestion-scope").textContent=(model.component||"No source")+(model.stream?" / "+model.stream:" / all local streams")+" · "+(model.interfaces.join(", ")||"no configured interface binding")+". "+(protocols.length?"Suggested protocols: "+protocols.join(", ")+".":"No configured protocol suggestions; no global presets substituted.")+" Pinned decoder/fixture hints are not validation results; nested RRC requires decoded fields. Typed filters are unchanged.";
 }
 function render(){
  state.revision++;
  const advanced=["search","identity-field","identity","from","to","observation"].filter(id=>$(id).value).length;
  $("advanced-count").textContent=advanced?" · "+advanced+" active":"";
  const protocol=$("protocol").selectedOptions[0];
  const filter={protocols:protocol?.dataset.protocols?JSON.parse(protocol.dataset.protocols):[],query:$("search").value,identityField:$("identity-field").value,identity:$("identity").value,from:$("from").value,to:$("to").value};
  state.visible=scopedPackets(state.windows,connection(),$("observation").value).filter(p=>matches(p,filter)).sort((a,b)=>compareEpoch(b.epoch,a.epoch)||a.id.localeCompare(b.id));
  const rows=state.visible.map(packet=>packetRow(document,packet,openDetail));
  if(!rows.length){const row=element("tr"),cell=element("td",state.windows.size?"No matching packet observations in the loaded windows. Check the protocol, other filters and selected capture. A zero count is not proof that the protocol is absent from the network.":"Select a capture file to load packet evidence. Protocol choices remain available before packets are loaded.");cell.colSpan=7;cell.className="trace-empty";row.append(cell);rows.push(row);}
  $("rows").replaceChildren(...rows);$("count").textContent=state.visible.length+" captured frame observations · "+state.windows.size+" loaded windows";
  $("protocol-note").textContent=(protocol?.dataset.label?protocol.dataset.label+" selected ("+filter.protocols.join(" OR ")+"). ":"")+"Protocol counts cover loaded decoded windows before other view filters, not all captured traffic. Nested RRC matches only when its decoder exposes RRC fields. Header-only/malformed results keep their status; choosing a protocol does not enable a decoder or start capture.";
  state.svg="";$("svg").disabled=true;$("msc").replaceChildren();$("msc-status").textContent="Selection changed; render this bounded window to refresh the MSC.";
 }
 function openDetail(packet){try{detail(packet);}catch(error){status("Cannot open packet details: "+error.message,true);}}
 function detail(packet){
  $("detail-title").textContent=packet.component+" · "+packet.capture+" · frame "+packet.frame;
  $("detail-title").textContent+=" · "+packet.summary;
  $("detail-context").textContent=(packet.connection_label?packet.connection_label+" · ":"")+"Recorded by "+packet.component+" / "+packet.stream+" · run "+packet.run+" · wire "+packet.source+" → "+packet.destination+" · "+packet.evidence+" · "+packet.decode_status+" · decoder "+packet.validation.status+" · policy "+packet.policy+" · decoded-window SHA256 "+packet.snapshot_sha256+" · expires "+packet.expires_at+". This hash is not a hash of the complete PCAP. Capture location does not prove send/receive processing.";
  function hex(offset=-1,length=0){const bytes=(packet.raw_hex||"").match(/.{1,2}/g)||[];const pre=$("hex");pre.replaceChildren();for(let i=0;i<bytes.length;i+=16){pre.append(document.createTextNode(i.toString(16).padStart(6,"0")+"  "));for(let j=i;j<Math.min(i+16,bytes.length);j++){const span=element(j>=offset&&j<offset+length?"mark":"span",bytes[j]+" ");pre.append(span);}pre.append(document.createTextNode("\n"));}if(!bytes.length)pre.textContent="Raw frame bytes unavailable; no bytes reconstructed.";}
  $("tree").replaceChildren();
  const count=packetTree(document,$("tree"),packet.layers,(key,raw)=>{
   const valid=Array.isArray(raw)&&Number.isInteger(raw[1])&&Number.isInteger(raw[2])&&raw[1]>=0&&raw[2]>0&&raw[1]+raw[2]<=(packet.raw_hex||"").length/2;
   hex(valid?raw[1]:-1,valid?raw[2]:0);
   $("field-status").textContent=valid?key+" · captured bytes "+raw[1]+"–"+(raw[1]+raw[2]-1):key+" · decoder supplied no usable captured-byte range; no bytes inferred.";
  });
  if(!count)$("tree").append(element("p","No decoded fields were supplied for this frame. Inspect the available captured bytes; no fields are inferred."));
  $("expand-all").disabled=$("collapse-all").disabled=!$("tree").querySelector("details");
  $("field-status").textContent="Expand a field group using its triangle, or choose Expand all. Click a field to highlight bytes when the decoder supplies offsets.";
  hex();$("download").href=api(packet.path,"artifact",fileQuery(packet));if(!$("detail").open)$("detail").showModal();
 }
 function renderSessions(sessions,path){
  const signature=JSON.stringify([path,source().stream,sessions,state.active?.run_id,state.policy,state.controlBusy]);
  if($("sessions").dataset.signature===signature)return;
  $("sessions").dataset.signature=signature;
  const open=new Map([...$("sessions").querySelectorAll("details[data-capture-key]")].map(d=>[d.dataset.captureKey,d.open]));
  const active=state.active&&!state.active.ended_at?state.active.run_id:"";
  const selected=source(),labels=new Map();
  const bindings=[...$("source-options").content.querySelectorAll("option[data-interface]")].map(o=>({component:o.dataset.name,stream:o.dataset.stream,interface:o.dataset.interface}));
  for(const stream of state.policy?.streams||[]){const scope=suggestions.scopedPresets(state.catalog,state.policy,bindings,selected.name,stream.name);const names=[...new Set(scope.presets.flatMap(p=>p.protocols))];labels.set(stream.name,stream.name+(names.length?" · "+names.join(" / "):""));}
  $("sessions").replaceChildren(captureLibraryView(document,sessions,source().stream,{
   busy:state.controlBusy,
   download:(session,file)=>api(path,"artifact",{run_id:session.run_id,stream:file.stream,capture:file.name}),
   view:(session,file)=>{const index=state.files.findIndex(f=>f.path===path&&f.run===session.run_id&&f.stream===file.stream&&f.name===file.name);if(index<0)return;$("file").value=String(index);$("start").value="1";state.generation++;facets();root.querySelector('[data-trace-tab="messages"]').click();load().catch(e=>status(e.message,true));},
   delete:(session,file)=>openCaptureDelete(path,session,file)
  },open,active,state.policy?.streams||[],labels));
 }
 let deleteTarget=null;
 function deleteFeedback(text,error=false){
  for(const id of ["delete-status","delete-result"]){$(id).textContent=text;$(id).classList.toggle("text-warning",error);}
  $("delete-result").hidden=false;
 }
 function captureDeleteChecks(path){return {
  authorize:async()=>await(await request(path+"api/v1/operation-token")).json(),
  inspect:async()=>{const data=await(await request(api(path,"sessions"))).json();if(data.schema_version!=="mmt.protocol-trace/v1")throw new Error("Invalid capture catalog schema");return data.sessions;}
 };}
 async function checkCaptureDelete(){
  const target=deleteTarget;
  if(!target||target.checking||state.controlBusy)return;
  target.ready=false;target.checking=true;
  $("delete-confirm").disabled=$("delete-recheck").disabled=true;
  $("delete-authorization-help").hidden=true;
  $("delete-status").textContent="Checking authorization and the selected file… No deletion sent.";
  $("delete-status").classList.remove("text-warning");
  try{
   if(target.path!==source().path)throw new Error("Recording source changed. Close and select the file again.");
   await prepareCaptureDelete(target.session,target.file,captureDeleteChecks(target.path));
   if(deleteTarget!==target||!$("delete-dialog").open)return;
   target.ready=true;
   $("delete-status").textContent="Authorized · selected file unchanged. Confirm deletion when ready.";
  }catch(error){
   if(deleteTarget!==target||!$("delete-dialog").open)return;
   $("delete-authorization-help").hidden=error.status!==403;
   $("delete-status").textContent=error.status===403?"Authorization required for this component. No deletion sent.":"Cannot confirm deletion: "+error.message+" No deletion sent.";
   $("delete-status").classList.add("text-warning");
  }finally{
   target.checking=false;
   if(deleteTarget===target&&$("delete-dialog").open){$("delete-confirm").disabled=!target.ready;$("delete-recheck").disabled=false;}
  }
 }
 function openCaptureDelete(path,session,file){
  if(state.controlBusy||path!==source().path)return;
  try{captureDeletePayload(session,file);}catch(error){deleteFeedback(error.message,true);return;}
  deleteTarget={path,session,file,ready:false,checking:false};
  $("delete-target").textContent=source().name+" / "+session.run_id+" / "+file.stream+" / "+file.name+" · "+file.bytes+" bytes";
  $("delete-authorization").href=path;
  $("delete-confirm").disabled=true;$("delete-close").disabled=false;$("delete-recheck").hidden=false;
  $("delete-dialog").showModal();
  checkCaptureDelete();
 }
 async function deleteCaptureFile(){
  if(!deleteTarget?.ready||deleteTarget.checking||state.controlBusy)return;
  const {path,session,file}=deleteTarget;
  if(path!==source().path){deleteFeedback("Recording source changed. Close and select the file again.",true);return;}
  state.generation++; // invalidate any decode/catalog started before this action
  state.controlBusy=true;renderCaptureControls();for(const b of $("sessions").querySelectorAll("button"))b.disabled=true;
  delete $("sessions").dataset.signature; // restore controls even if a rejected action leaves catalog data unchanged
  $("delete-confirm").disabled=$("delete-close").disabled=$("delete-recheck").disabled=true;
  let mutationAttempted=false;
  deleteFeedback("Checking component authorization for "+file.name+"…");
  try{
   const result=await deleteCaptureTransaction(session,file,{
    ...captureDeleteChecks(path),
    remove:async(body,csrf)=>{mutationAttempted=true;deleteFeedback("Deleting "+file.name+" on its owner…");return await(await request(path+"capture/api/v1/delete-file",{method:"POST",headers:{"Content-Type":"application/x-www-form-urlencoded","X-CSRF-Token":csrf},body})).json();},
    refresh:async()=>{await catalog();return state.files.filter(f=>f.path===path);}
   });
   for(const [key,window] of state.windows)if(window.packets.some(p=>p.path===path&&p.run===session.run_id&&p.stream===file.stream&&p.capture===file.name))state.windows.delete(key);
   if($("detail").open)$("detail").close();state.selected=null;facets();render();
   deleteFeedback((result.warning||"Deleted "+file.name+"; refreshed catalog confirms removal.")+" Recovery receipt: "+result.receipt.recovery_id+". Recoverable on its owning host; no disk space reclaimed. Other recordings unchanged.",!!result.warning);
   deleteTarget=null;
  }catch(error){
   if(!mutationAttempted){deleteTarget.ready=false;$("delete-authorization-help").hidden=error.status!==403;deleteFeedback("No deletion sent for "+file.name+": "+error.message+". Recheck authorization and file state before confirming again.",true);}
   else{deleteTarget=null;deleteFeedback("Deletion outcome unconfirmed for "+file.name+": "+error.message+". Close and refresh the owner before retrying. No automatic deletion retry.",true);}
  }
  finally{state.controlBusy=false;$("delete-close").disabled=false;$("delete-recheck").hidden=!deleteTarget;$("delete-recheck").disabled=false;renderCaptureControls();await catalog().catch(error=>{deleteFeedback($("delete-status").textContent+" Catalog refresh failed: "+error.message+"; displayed files may be stale.",true);});}
 }
 function renderCaptureControls(){
  const selected=source(),model=captureControlModel(state.policy,state.active,selected,$("gnb").value);
  $("start-capture").disabled=state.controlBusy||!model.allEnable;$("stop-capture").disabled=state.controlBusy||!model.close;
  $("run").readOnly=model.open||state.controlBusy;
  if(model.open)$("run").value=state.active.run_id;
  $("control-status").textContent=!model.supported?"Independent stream controls unavailable: this component/worker requires an upgrade. No whole-source fallback.":state.active?.status==="unavailable"?"Capture owner unavailable: "+state.active.error:model.blocked?"Capture disabled by policy, or the open run belongs to another gNB. Use the owning estate/component workspace.":model.open?"Open run "+state.active.run_id+" · "+state.active.status+". Disable affects only its named stream; close run is a separate action.":"No open capture run. Enter a unique run ID before enabling a stream.";
  const rows=model.rows.map(stream=>{const row=element("tr"),name=element("td",selected.name+" / "+stream.name),current=element("td",stream.state+(stream.generation?" · generation "+stream.generation:"")+(stream.error?" — "+stream.error:"")),actions=element("td");for(const [action,label,enabled] of [["start","Enable capture",stream.enable],["stop","Disable capture",stream.disable]]){const button=element("button",label,"btn btn-sm btn-outline-info me-2");button.type="button";button.disabled=state.controlBusy||!enabled;button.setAttribute("aria-label",label+" "+selected.name+" / "+stream.name);button.onclick=()=>control(action,"streams",stream.name);actions.append(button);}row.append(name,current,actions);return row;});
  $("capture-controls").replaceChildren(...rows);
 }
 function renderDecoders(policy){
  const area=$("decoders");area.replaceChildren(element("p","Capture "+(policy.enabled?"enabled":"disabled")+" · rotation "+(policy.rotation_bytes||0)+" bytes × "+(policy.rotation_files||0)+" files · decode window "+(policy.decode_max_packets||0)+" frames"));
  for(const stream of policy.streams||[])area.append(element("p",stream.name+" · "+stream.interface+" · "+stream.output_name+" · BPF: "+stream.capture_filter+" · intended coverage: "+(stream.coverage||"not declared")+" · decoders: "+((stream.dissectors||[]).join(", ")||"native tshark only")+" · pinned fixtures: "+(stream.validation_fixture_count||0)));
  for(const decoder of policy.dissectors||[]){const box=element("div",undefined,"trace-session");box.append(element("strong",decoder.name+" / "+decoder.protocol));box.append(element("p","Pinned SHA256: "+decoder.sha256));box.append(element("p","Loaded only for explicitly assigned streams. Hash checked before decoding; wire compatibility is not implied."));area.append(box);}
 }
 async function catalog(){
  const selected=source();$("maintenance").href=selected.path||"#";
  // Preserve rows/status during polling; only disable mutations until the owner
  // responds. Do not flash a false "upgrade required" state on every refresh.
  for(const b of $("capture-controls").querySelectorAll("button"))b.disabled=true;
  $("start-capture").disabled=$("stop-capture").disabled=true;
  if(!selected.path){state.policy=null;renderCaptureControls();$("sessions").replaceChildren();$("decoders").replaceChildren();status(selected.name?"No canonical capture endpoint is configured for "+selected.name+". Nothing is inferred from another component.":"Select a configured interface connection above. Component-local streams remain available through their own workspaces.",true);return;}
  const generation=state.generation;const old=chosen();let data;try{data=await(await request(api(selected.path,"sessions"))).json();}catch(error){if(generation===state.generation){state.policy=null;renderCaptureControls();facets();}throw error;}if(generation!==state.generation)return;
  if(data.schema_version!=="mmt.protocol-trace/v1"||!Array.isArray(data.sessions)||!data.policy)throw new Error("Invalid protocol catalog schema; endpoint may need upgrading.");
  state.policy=data.policy;state.active=data.active_session||null;state.files=[];$("file").replaceChildren(new Option("Select a recorded file",""));
  if(selected.stream&&!(data.policy.streams||[]).some(s=>s.name===selected.stream))throw new Error("Configured connection stream "+selected.stream+" is missing from the source's current capture policy. No alternative stream selected.");
  const scoped=scopeCatalog(data.sessions,selected,root.dataset.gnb);
  for(const file of scoped.files){const ref={...file,path:selected.path,evidencePath:selected.evidencePath,component:selected.name,connection:selected.connection,shared:selected.shared};state.files.push(ref);$("file").add(new Option(file.run+" / "+file.name+(selected.shared?" · run label "+file.gnb:""),String(state.files.length-1)));if(old&&old.run===ref.run&&old.name===ref.name&&old.stream===ref.stream&&old.path===ref.path)$("file").value=String(state.files.length-1);}
  renderSessions(scoped.sessions,selected.path);renderDecoders(data.policy);renderCaptureControls();facets();
  $("catalog-status").textContent=source().name+" · updated "+new Date().toISOString()+" · "+state.files.length+" files. Writing file first; closed files are deletable. Writing does not imply incoming packets.";
  if($("status").textContent.startsWith("Select a source."))status(selected.name+" · Select a capture file to view packets.");
 }
 async function load(){
  const ref=chosen();if(!ref)return;const generation=state.generation;const start=$("start").value;const query={...fileQuery(ref),start_frame:start,display_filter:$("display-filter").value};if(ref.connection)query.connection_id=ref.connection;
  if(!ref.evidencePath)throw new Error("Server-owned evidence endpoint is not configured; no direct-decoding fallback is used.");
  status("Decoding selected file/window on "+ref.component+"…");const snapshot=await(await request(ref.evidencePath+"?"+new URLSearchParams(query))).json();if(generation!==state.generation)return;
  if(!snapshot.snapshot_id||!snapshot.snapshot_sha256||snapshot.component!==ref.component||!snapshot.trace||!snapshot.trace.decoder_validation)throw new Error("Invalid server-owned evidence snapshot");const data=snapshot.trace;
  if(data.schema_version!=="mmt.protocol-trace/v1"||!Array.isArray(data.packets)||data.run_id!==ref.run||data.capture!==ref.name||data.stream!==ref.stream||data.gnb_id!==ref.gnb||(root.dataset.gnb&&!ref.shared&&data.gnb_id!==root.dataset.gnb)||(snapshot.connection?.id||"")!==(ref.connection||""))throw new Error("Trace identity/connection/schema mismatch");
  const key=recordingKey(ref);state.windows.set(key,{...data,packets:data.packets.map(packet=>({...packet,id:snapshot.snapshot_id+"/"+packet.id,packet_id:packet.id,snapshot_id:snapshot.snapshot_id,snapshot_sha256:snapshot.snapshot_sha256,expires_at:snapshot.expires_at,connection_id:snapshot.connection?.id||"",connection_label:snapshot.connection?.label||"",validation:data.decoder_validation,run:ref.run,path:ref.path,component:ref.component,policy:data.config_sha256,name:ref.name,capture:ref.name,stream:ref.stream}))});state.selected={...ref,packetLimit:data.packet_limit};facets();render();
  status("Decoded "+data.packets.length+" observations · frames "+start+"–"+(Number(start)+data.packet_limit-1)+" · "+(data.capture_growing?"capture still growing":"recorded capture")+" · "+ref.component+" · decoder: "+data.decoder_validation.status+" · snapshot expires "+snapshot.expires_at+". Collection is independent of view filters.",data.decoder_validation.status!=="fixture-validated");
 }
 async function refresh(){if(state.busy){state.pending=true;return;}state.busy=true;const generation=state.generation;try{await catalog();if(generation===state.generation)await load();}catch(error){if(generation===state.generation)status(error.message+" Displayed evidence is retained, not marked live.",true);}finally{state.busy=false;if(state.pending){state.pending=false;refresh();}}}
 async function control(action,scope="source",stream=""){
  const selected=source();if(!selected.path||state.controlBusy)return;
  const model=captureControlModel(state.policy,state.active,selected,$("gnb").value);
  if(!model.supported||model.blocked){status("Independent capture control is unavailable; refresh the source policy.",true);return;}
  const target=scope==="source"?"ALL streams on "+selected.name:selected.name+" / "+stream;
  const effect=scope==="source"?"This affects every configured interface on this component.": "Other streams and the other endpoint remain unchanged. The stream uses its configured BPF, not the display filter.";
  let payload;try{payload=captureControlPayload(action,scope,stream,$("run").value,$("gnb").value,model.open?state.active.revision:0);}catch(error){status(error.message,true);return;}
  if(!confirm((action==="start"?"Enable capture: ":"Disable capture: ")+target+" · run "+$("run").value+"? "+effect+(selected.shared?" Shared service: its stream can include other gNBs.":"")+" Existing captures are retained. Log levels and component execution are unchanged."))return;
  state.controlBusy=true;renderCaptureControls();
  try{
   const token=await(await request(selected.path+"api/v1/operation-token")).json();
   await request(api(selected.path,action),{method:"POST",headers:{"Content-Type":"application/x-www-form-urlencoded","X-CSRF-Token":token.csrf},body:payload});
   await catalog();status("Capture "+action+" completed: "+target+". Existing recordings retained; this is not a UE test verdict.");
  }catch(error){
   // A failed/timeout response does not imply rollback. Re-read actual state;
   // never retry a mutation automatically or stop the opposite endpoint.
   try{await catalog();}catch{}
   status("Capture "+action+" on "+target+": "+error.message+" Refresh owner state before retrying; a maintenance lease is required.",true);
  }finally{state.controlBusy=false;renderCaptureControls();}
 }
 async function msc(format){
  const revision=state.revision;
  try{if(root.dataset.mscEnabled!=="true")throw new Error("Private PlantUML renderer is not configured. Configure dashboard.protocol_msc; no public renderer is used.");if(!state.visible.length||state.visible.length>Number(root.dataset.mscLimit))throw new Error("Select 1–"+root.dataset.mscLimit+" observations using protocol, identity or time filters.");if(state.visible.some(p=>p.validation.status!=="fixture-validated"))throw new Error("MSC blocked: validate pinned decoder fixtures on the component, then refresh Messages. Hash matching alone is insufficient.");if(state.visible.some(p=>Date.parse(p.expires_at)<=Date.now()))throw new Error("Evidence window expired; refresh Messages before rendering MSC.");
   const selection=evidenceSelection(state.visible);const response=await request("/protocol-traces/msc",{method:"POST",headers:{"Content-Type":"application/json","X-Protocol-Trace":"1"},body:JSON.stringify({selection,format})});
   if(format==="source"){download(await response.text(),"observed-sequence.puml","text/plain");return;}
   const result=await response.json();if(revision!==state.revision)return;const doc=new DOMParser().parseFromString(result.svg,"image/svg+xml");if(doc.querySelector("parsererror")||doc.documentElement.localName!=="svg")throw new Error("Invalid renderer SVG");
   // Even the private renderer is treated as untrusted markup at this boundary.
   const allowed=new Set(["svg","g","defs","a","text","tspan","path","rect","line","polyline","polygon","circle","ellipse","title","desc"]);for(const node of doc.querySelectorAll("*"))if(!allowed.has(node.localName))node.remove();
   for(const node of doc.querySelectorAll("*")){for(const attribute of [...node.attributes]){if(attribute.name.startsWith("on")||(/href$/.test(attribute.name)&&!/^#packet-\d+$/.test(attribute.value))||/url\s*\(/i.test(attribute.value))node.removeAttribute(attribute.name);}}
   if(!Array.isArray(result.messages))throw new Error("MSC evidence links missing");const svg=document.importNode(doc.documentElement,true);svg.addEventListener("click",event=>{const a=event.target.closest("a");if(!a)return;event.preventDefault();const href=a.getAttribute("href")||a.getAttribute("xlink:href")||"";const n=/^#packet-(\d+)$/.exec(href);if(n){const message=result.messages[Number(n[1])];const packet=state.visible.find(p=>p.id===message?.id);if(packet)openDetail(packet);}});
   $("msc").replaceChildren(svg);state.svg=new XMLSerializer().serializeToString(svg);$("svg").disabled=false;$("msc-status").textContent=result.messages.length+" stored capture observations; clock alignment not established. Fixture validation is not standards conformance. Click an arrow label to inspect its packet.";
  }catch(error){if(revision===state.revision)$("msc-status").textContent=error.message;}
 }
 for(const button of root.querySelectorAll("[data-trace-tab]"))button.onclick=()=>{for(const tab of root.querySelectorAll("[data-trace-tab]"))tab.classList.toggle("active",tab===button);for(const panel of root.querySelectorAll("[data-trace-panel]"))panel.hidden=panel.dataset.tracePanel!==button.dataset.traceTab;for(const control of root.querySelectorAll("[data-trace-evidence]"))control.hidden=["captures","decoders"].includes(button.dataset.traceTab);$("refresh").textContent=button.dataset.traceTab==="captures"?"Refresh catalog":"Refresh evidence";if(button.dataset.traceTab==="captures")refreshCatalog();};
 for(const id of ["protocol","search","identity-field","identity","from","to","observation"])$(id).addEventListener("input",()=>{renderSuggestions();render();});
 $("connection").onchange=selectConnection;
 $("gnb").oninput=renderCaptureControls;
 $("source").onchange=()=>{resetSource();refresh();};$("file").onchange=()=>{$("start").value="1";state.generation++;facets();load().catch(e=>status(e.message,true));};
 $("refresh").onclick=()=>{if(!root.querySelector('[data-trace-panel="captures"]').hidden)refreshCatalog();else refresh();};$("next").onclick=()=>{if(state.selected){$("start").value=Number($("start").value)+state.selected.packetLimit;load().catch(e=>status(e.message,true));}};
 let debounce;for(const id of ["display-filter","start"])$(id).oninput=()=>{renderSuggestions();state.generation++;clearTimeout(debounce);debounce=setTimeout(()=>load().catch(e=>status(e.message,true)),300);};
 $("clear").onclick=()=>{state.windows.clear();facets();render();};$("start-capture").onclick=()=>control("start");$("stop-capture").onclick=()=>control("stop");
 $("delete-confirm").onclick=deleteCaptureFile;$("delete-recheck").onclick=checkCaptureDelete;$("delete-close").onclick=()=>{$("delete-dialog").close();deleteTarget=null;};
 $("delete-dialog").addEventListener("cancel",event=>{if(state.controlBusy)event.preventDefault();else deleteTarget=null;});
 $("render").onclick=()=>msc("svg");$("puml").onclick=()=>msc("source");$("svg").onclick=()=>download(state.svg,"observed-sequence.svg","image/svg+xml");
 $("expand-all").onclick=()=>{for(const group of $("tree").querySelectorAll("details"))group.open=true;};
 $("collapse-all").onclick=()=>{for(const group of $("tree").querySelectorAll("details"))group.open=false;};
 $("probe").onclick=async()=>{const selected=source(),generation=state.generation;$("probe-result").textContent="Checking tools and running configured pinned-fixture assertions…";try{if(!selected.path)throw new Error("No capture endpoint configured");const data=await(await request(api(selected.path,"decoders"))).json();if(generation===state.generation)$("probe-result").textContent=JSON.stringify(data,null,2)+"\nRefresh Messages to obtain a snapshot carrying this validation result.";}catch(error){if(generation===state.generation)$("probe-result").textContent=error.message;}};
 async function refreshCatalog(automatic=false){if(state.busy||state.controlBusy)return;if(automatic&&($("sessions").contains(document.activeElement)||$("sessions").querySelector("button:hover,a:hover,summary:hover")))return;state.busy=true;try{await catalog();}catch(error){$("catalog-status").textContent="Catalog refresh failed: "+error.message+" · displayed files may be stale.";delete $("sessions").dataset.signature;for(const b of $("sessions").querySelectorAll("button"))b.disabled=true;}finally{state.busy=false;}}
 const interval=Number(root.dataset.refreshMs);if(interval>0)state.timer=setInterval(()=>{if(document.hidden)return;if(!root.querySelector('[data-trace-panel="captures"]').hidden)refreshCatalog(true);else if($("auto").checked)refresh();},interval);else $("auto").disabled=true;
 async function initialize(){
  const catalog=await(await request("/static/protocol-filters.json")).json();
  if(catalog.schema_version!=="mmt.protocol-filter-presets/v2"||!Array.isArray(catalog.presets)||!catalog.presets.length||!catalog.interfaces||Object.values(catalog.interfaces).some(p=>!Array.isArray(p)||p.some(v=>typeof v!=="string"||!/^[a-z0-9_-]+$/.test(v))))throw new Error("Invalid protocol-filter catalog");
  const ids=new Set();for(const preset of catalog.presets){
   if(typeof preset.id!=="string"||!preset.id||ids.has(preset.id)||typeof preset.label!=="string"||!Array.isArray(preset.protocols)||!preset.protocols.length||preset.protocols.some(p=>typeof p!=="string"||!/^[a-z0-9_-]+$/.test(p)))throw new Error("Invalid protocol-filter preset");ids.add(preset.id);
  }
  state.catalog=catalog;
  const requested=new URLSearchParams(location.search).get("connection");
  if(requested){const option=[...$("connection").options].find(o=>o.value===requested&&!o.disabled);if(!option)throw new Error("Requested connection is not available in this workspace");$("connection").value=requested;}
  selectConnection();
 }
 initialize().catch(error=>status(error.message+" Protocol-filter initialization failed; reload after the catalog is available.",true));
})();
