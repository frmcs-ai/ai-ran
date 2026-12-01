const {test}=require('node:test');
const assert=require('node:assert/strict');
const {normalizeIdentity,matches,evidenceSelection,compareEpoch,packetRow,packetTree,hasProtocol,protocolOptions,scopeCatalog,scopedPackets,recordingKey}=require('./protocol-traces.js');
const filterCatalog=require('../../../../libs/webui/protocol-filters.json');
const {captureControlModel,captureControlPayload}=require('./protocol-traces.js');
const {captureInterfaceGroups,formatCaptureBytes,captureDeletePayload,captureLibraryView}=require('./protocol-traces.js');
const {prepareCaptureDelete,deleteCaptureTransaction}=require('./protocol-traces.js');
test('deletion authorization failures never send a mutation',async()=>{
 const session={run_id:'run',gnb_id:'12347'},file={name:'one.pcapng',stream:'e2',deletable:true,file_version:'a'.repeat(64)};
 let writes=0;
 const io={authorize:async()=>{throw new Error('active component maintenance lease required');},remove:async()=>{writes++;}};
 await assert.rejects(deleteCaptureTransaction(session,file,io),/lease required/);
 await assert.rejects(deleteCaptureTransaction(session,file,{...io,authorize:async()=>({})}),/no operation token/);
 assert.equal(writes,0);
});
test('delete verifies exact receipt and refreshed library, without retrying mutations',async()=>{
 const session={run_id:'run',gnb_id:'12347'},file={name:'one.pcapng',stream:'e2',deletable:true,file_version:'a'.repeat(64)};
 let writes=0;
 const io={authorize:async()=>({csrf:'test'}),inspect:async()=>[{...session,policy_matches:true,files:[file]}],remove:async(body,csrf)=>{assert.equal(csrf,'test');writes++;return {...Object.fromEntries(body),recovery_id:'receipt'};},refresh:async()=>[]};
 assert.deepEqual(await deleteCaptureTransaction(session,file,io),{receipt:{run_id:'run',gnb_id:'12347',stream:'e2',capture:'one.pcapng',file_version:'a'.repeat(64),recovery_id:'receipt'}});
 assert.match((await deleteCaptureTransaction(session,file,{...io,refresh:async()=>[{...file,run:'run'}]})).warning,/still listed/);
 assert.match((await deleteCaptureTransaction(session,file,{...io,refresh:async()=>{throw new Error('offline');}})).warning,/Owner confirmed deletion.*refresh failed/);
 assert.equal(writes,3);
 await assert.rejects(deleteCaptureTransaction(session,file,{...io,remove:async()=>({recovery_id:'foreign'})}),/Invalid deletion receipt/);
});
test('authorization recheck is read-only, validates the selected file, and never retries deletion',async()=>{
 const session={run_id:'run',gnb_id:'12347'},file={name:'one.pcapng',stream:'e2',deletable:true,file_version:'a'.repeat(64)};
 let authorized=false,writes=0;
 const io={authorize:async()=>{if(!authorized)throw new Error('lease required');return {csrf:'test'};},inspect:async()=>[{...session,policy_matches:true,files:[file]}],remove:async()=>{writes++;throw new Error('connection lost');}};
 await assert.rejects(prepareCaptureDelete(session,file,io),/lease required/);
 authorized=true;
 await prepareCaptureDelete(session,file,io);
 assert.equal(writes,0,'acquiring/rechecking authorization cannot delete');
 authorized=false;
 await assert.rejects(deleteCaptureTransaction(session,file,io),/lease required/);
 assert.equal(writes,0,'confirmation must recheck an expired lease');
 authorized=true;
 await prepareCaptureDelete(session,file,{...io,inspect:async()=>[{...session,policy_matches:false,files:[file]}]});
 for(const current of [[],[{...session,gnb_id:'other',policy_matches:true,files:[file]}],[{...session,policy_matches:true,files:[]}],[{...session,policy_matches:true,files:[{...file,deletable:false}]}],[{...session,policy_matches:true,files:[{...file,file_version:'b'.repeat(64)}]}]]){
  await assert.rejects(deleteCaptureTransaction(session,file,{...io,inspect:async()=>current}));
 }
 assert.equal(writes,0,'stale/missing/protected/foreign files cannot be deleted');
 await assert.rejects(deleteCaptureTransaction(session,file,io),/connection lost/);
 assert.equal(writes,1,'an uncertain mutation is never automatically retried');
});
test('capture deletion uses visible confirmation and persistent result, not native confirm',()=>{
 const fs=require('node:fs');const source=fs.readFileSync(__dirname+'/protocol-traces.js','utf8');
 const template=fs.readFileSync(__dirname+'/../templates/protocol_traces.html','utf8');
 const deletion=source.slice(source.indexOf('function openCaptureDelete'),source.indexOf('function renderCaptureControls'));
 assert.doesNotMatch(deletion,/\bconfirm\(/);assert.match(deletion,/showModal\(\)/);
 for(const id of ['delete-dialog','delete-confirm','delete-close','delete-status','delete-result','delete-authorization','delete-recheck','delete-authorization-help'])assert.ok(template.includes('id="trace-'+id+'"'));
 assert.match(template,/id="trace-delete-confirm"[^>]* disabled/);
 assert.match(deletion,/checkCaptureDelete\(\)/);
 assert.match(source,/deleteTarget!==target\|\|!\$\("delete-dialog"\)\.open/,'late readiness checks cannot enable a replaced/closed selection');
});
test('capture library groups interfaces, limits connection scope, orders newest first',()=>{
 const s={streams:[{name:'f1-c',status:'running'},{name:'e2',status:'idle'}],files:[{stream:'f1-c',name:'old',modified_at:'2026-01-01'},{stream:'f1-c',name:'new',modified_at:'2026-01-02'},{stream:'e2',name:'e2'}]};
 assert.deepEqual(captureInterfaceGroups([s]).map(g=>g.name),['e2','f1-c']);assert.deepEqual(captureInterfaceGroups([s],'f1-c')[0].files.map(f=>f.file.name),['new','old']);assert.equal(captureInterfaceGroups([s],'missing').length,0);
 assert.equal(formatCaptureBytes(308),'308 B');assert.equal(formatCaptureBytes(1048576),'1.0 MiB');
});
test('delete requires explicit owner file version and permission, never infers from growing alone',()=>{
 const s={run_id:'run',gnb_id:'12347'},f={stream:'f1-c',name:'one.pcapng',file_version:'a'.repeat(64),deletable:true};
 assert.equal(captureDeletePayload(s,f).get('capture'),'one.pcapng');assert.equal(captureDeletePayload(s,f).get('gnb_id'),'12347');
 assert.throws(()=>captureDeletePayload(s,{...f,deletable:false,delete_blocked:'Active generation protected'}),/Active/);assert.throws(()=>captureDeletePayload(s,{...f,deletable:undefined}),/unavailable/);assert.throws(()=>captureDeletePayload(s,{...f,file_version:''}),/unavailable/);
});
test('interface library uses exact owner writer identity, not timestamps or generation',()=>{
 const make=(name,at,growing=false)=>({stream:'e2',name,modified_at:at,growing});
 const current={run_id:'now',streams:[{name:'e2',status:'running',current_file:'older'}],files:[make('older','2026-08-31T00:00:00Z',true),make('newest','2026-08-31T00:01:00Z')]};
 const old={run_id:'before',files:[make('newest','2026-08-30T00:00:00Z'),make('old-clock-ahead','2026-09-01T00:00:00Z')]};
 const groups=captureInterfaceGroups([old,current],'','now',[{name:'f1-c'}]);
 assert.deepEqual(groups.map(g=>g.name),['e2','f1-c']);
 assert.equal(groups[0].files.length,4);assert.equal(groups[0].current.file.name,'older');assert.equal(groups[0].files[0].session.run_id,'now');
 assert.equal(groups[0].files.filter(f=>f.file.name==='newest').length,2);
 assert.equal(groups[1].files.length,0);assert.equal(groups[1].current,null);
 assert.equal(captureInterfaceGroups([old,current],'e2','missing')[0].current,null);
 assert.equal(captureInterfaceGroups([{...current,ended_at:'2026-08-31T00:02:00Z'}],'e2','now')[0].current,null);
 const rotated={...current,streams:[{name:'e2',status:'running',current_file:'next'}],files:[...current.files.map(f=>({...f,growing:false})),make('next','2026-08-31T00:02:00Z',true)]};
 assert.equal(captureInterfaceGroups([old,rotated],'e2','now')[0].current.file.name,'next');
 assert.equal(captureInterfaceGroups([{...current,streams:[{name:'e2',status:'stopped'}]}],'e2','now')[0].current,null);
 const ambiguous={...current,files:current.files.map(f=>({...f,growing:true}))};
 assert.equal(captureInterfaceGroups([ambiguous],'e2','now')[0].current,null);
 assert.match(captureInterfaceGroups([ambiguous],'e2','now')[0].writerError,/Conflicting/);
 assert.equal(captureInterfaceGroups([{...current,streams:[{name:'e2',status:'running',current_file:'older',writer_error:'lost notifications'}]}],'e2','now')[0].current,null);
});
test('flattened library actions keep exact run identity and reveal metadata only on demand',()=>{
 const d={createElement(tag){return {tag,children:[],dataset:{},attributes:{},append(...n){this.children.push(...n);},setAttribute(k,v){this.attributes[k]=v;}};}};
 const file={stream:'e2',name:'same.pcapng',modified_at:'2026-08-31T00:00:00Z',bytes:10,deletable:true,file_version:'a'.repeat(64)};
 const sessions=['one','two'].map(run_id=>({run_id,gnb_id:'12347',policy_matches:true,files:[file]}));
 const calls=[],actions={view:(s,f)=>calls.push(['view',s.run_id,f.name]),download:(s,f)=>'/'+s.run_id+'/'+f.name,delete:(s,f)=>calls.push(['delete',s.run_id,f.name])};
 const tree=captureLibraryView(d,sessions,'',actions),all=[];function walk(n){all.push(n);for(const c of n.children||[])walk(c);}walk(tree);
 assert.equal(tree.children.length,1);assert.equal(tree.children[0].open,true);
 const details=all.filter(n=>n.className==='capture-file-details');assert.equal(details.length,2);assert.ok(details.every(n=>!n.open));
 const buttons=all.filter(n=>n.textContent==='Delete');buttons[0].onclick();buttons[1].onclick();
 assert.deepEqual(calls,[['delete','one','same.pcapng'],['delete','two','same.pcapng']]);
 assert.equal(all.filter(n=>n.tag==='a')[1].href,'/two/same.pcapng');
});
test('library exposes compact per-file controls, protects active files, preserves disclosure state',()=>{
 const d={createElement(tag){return {tag,children:[],dataset:{},attributes:{},append(...n){this.children.push(...n);},setAttribute(k,v){this.attributes[k]=v;}};}};
 const session={run_id:'run',gnb_id:'12347',status:'running',policy_matches:true,config_sha256:'a',streams:[{name:'f1-c',status:'running'}],files:[{name:'<unsafe>.pcapng',stream:'f1-c',bytes:308,modified_at:'2026-01-01',growing:true,deletable:false,delete_blocked:'Active generation'}]};
 let deleted=false;const actions={download:()=>'/artifact',delete:()=>{deleted=true;},view:()=>{}};
 const tree=captureLibraryView(d,[session],'f1-c',actions,new Map([['stream/f1-c',false]]),'run');
 const all=[];function walk(n){all.push(n);for(const c of n.children||[])walk(c);}walk(tree);
 assert.equal(all.some(n=>n.dataset?.captureKey==='run/run'),false);assert.equal(all.find(n=>n.dataset?.captureKey==='stream/f1-c').open,false);
 assert.equal(all.find(n=>n.textContent==='Delete').disabled,true);assert.ok(all.some(n=>n.textContent==='<unsafe>.pcapng'));assert.ok(!all.some(n=>n.innerHTML));assert.equal(deleted,false);
 assert.deepEqual(all.filter(n=>n.tag==='th').map(n=>n.textContent),['Capture file','Size','Last written (UTC)','File state','Actions']);
});
test('capture control requires capability and explicit scope, never widens missing stream',()=>{
 assert.throws(()=>captureControlPayload('start','streams','','run','12347',1),/disagree/);
 assert.throws(()=>captureControlPayload('stop','source','f1-c','run','12347',1),/disagree/);
 assert.throws(()=>captureControlPayload('start','streams','f1-c','','12347'),/explicit/);
 const body=captureControlPayload('stop','streams','f1-c','run','12347',42);
 assert.deepEqual([...body],[['scope','streams'],['run_id','run'],['gnb_id','12347'],['revision','42'],['stream','f1-c'],['status','aborted']]);
 const missing=captureControlModel({enabled:true,streams:[{name:'f1-c'}]},null,{stream:'f1-c'},'12347');
 assert.equal(missing.supported,false);assert.equal(missing.rows[0].enable,false);
});
test('capture rows are source/stream specific with independent states and explicit whole-source close',()=>{
 const policy={enabled:true,control_schema:'mmt.capture-control/v2',streams:[{name:'f1-c'},{name:'ng-c'}]};
 const session={run_id:'run',gnb_id:'12347',status:'running',streams:[{name:'f1-c',status:'stopped',generation:1},{name:'ng-c',status:'running',generation:1}]};
 const model=captureControlModel(policy,session,{stream:'f1-c'},'12347');
 assert.equal(model.rows.length,1);assert.equal(model.rows[0].enable,true);assert.equal(model.rows[0].disable,false);assert.equal(model.close,true);assert.equal(model.allEnable,false);
 const all=captureControlModel(policy,session,{},'12347');assert.equal(all.rows[1].disable,true);
 const foreign=captureControlModel(policy,session,{stream:'f1-c'},'other');assert.equal(foreign.blocked,true);assert.equal(foreign.close,false);
 const down=captureControlModel(policy,{status:'unavailable'}, {},'12347');assert.ok(down.rows.every(r=>!r.enable&&!r.disable));
});
test('connection file selection uses explicit streams; shared run labels are not isolation',()=>{
 const sessions=[{run_id:'a',gnb_id:'12347',files:[{stream:'f1-c',name:'f1.pcapng'},{stream:'e1',name:'e1.pcapng'}]},{run_id:'b',gnb_id:'other',files:[{stream:'f1-c',name:'other.pcapng'}]}];
 assert.deepEqual(scopeCatalog(sessions,{stream:'f1-c',shared:false},'12347').files.map(f=>f.name),['f1.pcapng']);
 assert.equal(scopeCatalog(sessions,{stream:'f1-c',shared:true},'12347').files.length,2);
 assert.equal(scopeCatalog(sessions,{stream:'missing',shared:false},'12347').files.length,0);
});
test('interface and recording filters preserve both observations without merging identical frames',()=>{
 const frames=[{component:'cp',stream:'f1-c',connection_id:'link',frame:'1'},{component:'du',stream:'f1-c',connection_id:'link',frame:'1'},{component:'cp',stream:'e1',connection_id:'other',frame:'1'}];
 const windows=new Map(frames.map(p=>[recordingKey(p),{packets:[p]}]));
 assert.equal(scopedPackets(windows,'link').length,2);
 assert.deepEqual(scopedPackets(windows,'link','du/f1-c'),[frames[1]]);
 assert.equal(scopedPackets(windows,'other','du/f1-c').length,0);
});
const packet={id:'a',epoch:'2',protocols:['ngap'],summary:'NGSetup',fields:{cause:['radioNetwork']},identities:{'ngap.RAN_UE_NGAP_ID':['16','32']},source:'a',destination:'b',component:'cp',frame:'1'};
test('UE identity equality is numeric and exact, not a substring or inferred mapping',()=>{assert.equal(normalizeIdentity('0x0010'),'16');assert.equal(normalizeIdentity('9007199254740993'),'9007199254740993');assert.ok(matches(packet,{identity:'0x10'}));assert.ok(!matches(packet,{identity:'1'}));assert.ok(!matches(packet,{identity:'16',identityField:'mac.rnti'}));});
test('Protocol, message, time and IE filters apply together',()=>{assert.ok(matches(packet,{protocol:'ngap',query:'radionetwork',from:'1',to:'2'}));assert.ok(!matches(packet,{protocol:'f1ap'}));assert.ok(!matches(packet,{from:'3'}));assert.ok(!matches(packet,{to:'1'}));});
test('MSC sends only server snapshot/packet IDs, never browser labels or peers',()=>{const rows=evidenceSelection([{...packet,snapshot_id:'window',packet_id:'frame-1'},{...packet,snapshot_id:'window',packet_id:'frame-2',source:'invented'}]);assert.deepEqual(rows,[{snapshot_id:'window',packet_ids:['frame-1','frame-2']}]);assert.throws(()=>evidenceSelection([packet]),/identity missing/);});
test('epoch ordering and filtering preserve nanoseconds at current epochs',()=>{assert.equal(compareEpoch('1788036000.000000001','1788036000.000000002'),-1);assert.equal(compareEpoch('1.0','1'),0);assert.equal(compareEpoch('-1.1','-1.2'),1);assert.ok(!matches({...packet,epoch:'1788036000.000000001'},{from:'1788036000.000000002'}));});

// Small DOM contract double. Native focus, click bubbling, summary toggling and
// dialog behavior are exercised separately with the loopback browser fixture.
const doc={createElement(tag){return {tag,children:[],attributes:{},append(...nodes){this.children.push(...nodes);},setAttribute(key,value){this.attributes[key]=value;}};}};
test('packet row has an explicit accessible Inspect button and one common click handler',()=>{
 const selected=[];const row=packetRow(doc,{...packet,decode_status:'decoded'},p=>selected.push(p));
 assert.equal(row.children.length,7);
 assert.equal(row.children[5].children[0].textContent,'NGSetup');
 assert.equal(row.children[6].children[0].textContent,'decoded');
 const button=row.children[0].children[0];
 assert.equal(button.tag,'button');assert.equal(button.type,'button');assert.match(button.textContent,/Inspect/);
 assert.equal(button.attributes['aria-haspopup'],'dialog');assert.equal(button.attributes['aria-controls'],'trace-detail');
 assert.equal(button.attributes['aria-label'],'Inspect frame 1 from cp');
 assert.equal(button.onclick,undefined);row.onclick();assert.equal(selected.length,1);assert.equal(selected[0].frame,'1');
});
test('decoded tree opens protocol groups, preserves nested arrays, and exposes supplied byte metadata only',()=>{
 const root=doc.createElement('div');const selected=[];
 const raw=['0015',0,2,0,1];const value={ngap_raw:raw,ngap:{'ngap.procedureCode':'21','ngap.procedureCode_raw':raw,ies:[{value:'16'},{value:'32'}]}};
 assert.equal(packetTree(doc,root,value,(key,range)=>selected.push({key,range})),1);
 const protocol=root.children[0];assert.equal(protocol.tag,'details');assert.equal(protocol.open,true);assert.equal(protocol.children[0].textContent,'ngap');
 const field=protocol.children[1];assert.equal(field.textContent,'ngap.procedureCode: 21');field.onclick();assert.deepEqual(selected,[{key:'ngap.procedureCode',range:raw}]);
 const ies=protocol.children[2];assert.equal(ies.open,false);assert.equal(ies.children[0].textContent,'ies');
 assert.equal(ies.children[1].children[1].textContent,'value: 16');assert.equal(ies.children[2].children[1].textContent,'value: 32');
 assert.equal(packetTree(doc,doc.createElement('div'),null,()=>{}),0);
});
test('untrusted decoder strings are text nodes, never HTML',()=>{
 const root=doc.createElement('div');packetTree(doc,root,{'<img onerror=alert(1)>':{'<script>':'<svg onload=alert(1)>'}},()=>{});
 assert.equal(root.children[0].children[0].textContent,'<img onerror=alert(1)>');
 assert.equal(root.children[0].children[1].textContent,'<script>: <svg onload=alert(1)>');
 assert.equal(root.children[0].children[1].innerHTML,undefined);
});
test('named presets remain selectable before capture loading and at zero count',()=>{
 assert.equal(filterCatalog.schema_version,'mmt.protocol-filter-presets/v2');
 const presets=protocolOptions(filterCatalog.presets,[],'rrc');
 for(const id of ['rrc','e1ap','ngap','f1ap','e2ap','nfapi','mac-nr','rlc-nr','pdcp-nr']){
  assert.ok(presets.some(p=>p.id===id&&p.count===0));
 }
 assert.equal(new Set(presets.map(p=>p.id)).size,presets.length);
});
test('nested RRC matches decoded field prefixes but never opaque containers or log text',()=>{
 const nested={...packet,protocols:['sctp','f1ap'],fields:{'f1ap.procedureCode':['12'],'nr-rrc.rrc_TransactionIdentifier':['1']}};
 assert.ok(hasProtocol(nested,'nr-rrc'));assert.ok(matches(nested,{protocols:['nr-rrc']}));
 assert.ok(!hasProtocol({...nested,fields:{'f1ap.RRCContainer':['deadbeef']}},'nr-rrc'));
 assert.ok(!hasProtocol({...nested,summary:'nr-rrc mentioned in log',fields:{'nr-rrc_raw':['deadbeef'],'nr-rrcx.field':['1']}},'nr-rrc'));
 assert.ok(!matches(nested,{protocols:['nr-rrc'],identity:'99'}));
});
test('nFAPI family includes native and owned OAI protocols without merging packet evidence',()=>{
 const packets=['nfapi','mmt_oai_p5','mmt_oai_p7','udp'].map((protocol,n)=>({...packet,id:String(n),protocols:[protocol],fields:{}}));
 const choice=protocolOptions(filterCatalog.presets,packets,'nfapi').find(p=>p.id==='nfapi');
 assert.equal(choice.count,3);assert.equal(packets.filter(p=>matches(p,{protocols:choice.protocols})).length,3);
 assert.ok(!matches({...packet,protocols:['udp'],summary:'nFAPI raw bytes',fields:{}},{protocols:choice.protocols}));
});
test('custom observed dissectors are added and selected missing protocols never become All',()=>{
 const packets=[{...packet,protocols:['custom_wire']}];
 const found=protocolOptions(filterCatalog.presets,packets,'custom_wire').find(p=>p.id==='custom_wire');
 assert.equal(found.count,1);assert.deepEqual(found.protocols,['custom_wire']);
 const absent=protocolOptions(filterCatalog.presets,[],'custom_wire').find(p=>p.id==='custom_wire');
 assert.equal(absent.count,0);assert.deepEqual(absent.protocols,['custom_wire']);
});
