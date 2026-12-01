/* Copyright (c) 2026 MakeMyTechnology. All rights reserved. */
"use strict";
let captureBusy=false;
let captureRevision=null;
let capturePolicy=null,protocolCatalog=null;
const captureElement=id=>document.getElementById(id);
function captureSuggestions(){
 const list=captureElement("protocol-filter-suggestions"),stream=captureElement("stream").value;
 if(!protocolCatalog){list.replaceChildren();return;}
 const model=window.MMTProtocolSuggestions.scopedPresets(protocolCatalog,capturePolicy,[],"",stream);
 const options=model.presets.flatMap(p=>p.protocols.map(value=>({value,label:p.label+" · configured decoder / fixture"})));
 window.MMTProtocolSuggestions.renderList(document,list,window.MMTProtocolSuggestions.expressionSuggestions(captureElement("filter").value,options));
 captureElement("filter-scope").textContent=stream+" · "+(options.length?"Configured decoder/fixture suggestions: "+[...new Set(options.map(o=>o.value))].join(", "):"No protocol hints configured for this stream; no global presets substituted")+". Not a decoder-validation claim. Tab / → accepts; ↑ / ↓ selects. Typed filters remain unchanged.";
}
async function captureRequest(path,options={}){
 const response=await fetch(path,{cache:"no-store",credentials:"same-origin",...options});
 if(!response.ok)throw new Error(await response.text());
 return response.json();
}
async function refreshCapture(){
 try{
  const data=await captureRequest("api/v1/status"),session=data.session;
  capturePolicy=data.policy;captureSuggestions();
  const open=!!session&&!session.ended_at&&["running","idle","degraded","starting","stopping"].includes(session.status);
  const available=data.policy.enabled&&data.policy.control_schema==="mmt.capture-control/v2"&&session?.status!=="unavailable";
  captureRevision=open?session.revision:0;
  captureElement("run").readOnly=captureElement("gnb").readOnly=open||captureBusy;
  if(open){captureElement("run").value=session.run_id;captureElement("gnb").value=session.gnb_id;}
  captureElement("control-status").textContent=!available?"Capture policy/owner unavailable; no whole-source fallback.":open?"Open run "+session.run_id+" · "+session.status+". Disable retains files and leaves the run open.":"No open run. Enter a unique run ID and gNB label.";
  for(const row of document.querySelectorAll("[data-state]")){
   const stream=open?(session.streams||[]).find(s=>s.name===row.dataset.state):null;
   row.textContent=(stream?.status||"idle")+(stream?.generation?" · generation "+stream.generation:"")+(stream?.error?" · "+stream.error:"");
  }
  for(const button of document.querySelectorAll("[data-action]")){
   const stream=open?(session.streams||[]).find(s=>s.name===button.dataset.stream):null;
   const changing=["starting","stopping"].includes(stream?.status);
   const allowed=button.dataset.scope==="source"?(button.dataset.action==="stop"?open:!open||!(session.streams||[]).some(s=>["running","starting","stopping"].includes(s.status))):button.dataset.action==="start"?stream?.status!=="running"&&!changing:stream?.status==="running";
   button.disabled=captureBusy||!available||!allowed;
  }
 }catch(error){
  capturePolicy=null;captureSuggestions();
  captureRevision=null;
  for(const button of document.querySelectorAll("[data-action]"))button.disabled=true;
  captureElement("control-status").textContent=error.message+"; capture state unavailable.";
 }
}
async function mutateCapture(button){
 if(captureBusy)return;
 const action=button.dataset.action,scope=button.dataset.scope||"streams",stream=button.dataset.stream;
 if(!Number.isSafeInteger(captureRevision)){captureElement("control-status").textContent="Refresh the capture owner revision first.";return;}
 const body=new URLSearchParams({scope,run_id:captureElement("run").value,gnb_id:captureElement("gnb").value,revision:String(captureRevision)});
 if(scope==="streams")body.set("stream",stream);
 if(action==="stop")body.set("status","aborted");
 if(!body.get("run_id")||!body.get("gnb_id")){captureElement("control-status").textContent="Explicit run ID and gNB label are required.";return;}
 if(!confirm((action==="start"?"Enable ":"Disable ")+(scope==="source"?"ALL streams on this component":stream)+" · run "+body.get("run_id")+"? Existing files remain. The other endpoint and application logs are unchanged. A shared stream may record multiple peers/gNBs."))return;
 captureBusy=true;await refreshCapture();
 try{
  const token=await captureRequest("../api/v1/operation-token");
  const result=await captureRequest("api/v1/"+action,{method:"POST",headers:{"Content-Type":"application/x-www-form-urlencoded","X-CSRF-Token":token.csrf},body});
  captureElement("result").textContent=JSON.stringify(result,null,2);
 }catch(error){captureElement("result").textContent=error.message+"; refresh actual state before retrying. No automatic mutation retry.";}
 finally{captureBusy=false;await refreshCapture();}
}
// Decode arguments are never forwarded to the privileged capture lifecycle.
async function callAPI(action){
 if(action!=="decode")return;
 try{
  const token=await captureRequest("../api/v1/operation-token");
  const body=new URLSearchParams({run_id:captureElement("run").value,stream:captureElement("stream").value,capture:captureElement("capture").value,display_filter:captureElement("filter").value});
  const result=await captureRequest("api/v1/decode",{method:"POST",headers:{"Content-Type":"application/x-www-form-urlencoded","X-CSRF-Token":token.csrf},body});
  captureElement("result").textContent=JSON.stringify(result,null,2);
 }catch(error){captureElement("result").textContent=error.message;}
}
for(const button of document.querySelectorAll("[data-action]"))button.onclick=()=>mutateCapture(button);
captureElement("refresh-control").onclick=refreshCapture;
captureElement("stream").addEventListener("change",captureSuggestions);
captureElement("filter").addEventListener("input",captureSuggestions);
captureRequest("protocol-filters.json").then(catalog=>{
 if(catalog.schema_version!=="mmt.protocol-filter-presets/v2"||!Array.isArray(catalog.presets)||!catalog.interfaces)throw new Error("Invalid protocol suggestion catalog");
 protocolCatalog=catalog;captureSuggestions();
}).catch(error=>{captureElement("filter-scope").textContent="Suggestions unavailable: "+error.message;});
refreshCapture();
