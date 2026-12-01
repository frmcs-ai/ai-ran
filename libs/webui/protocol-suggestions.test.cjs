const {test}=require('node:test');
const assert=require('node:assert/strict');
const {scopedPresets,observedTokens,expressionSuggestions,renderList}=require('./protocol-suggestions.js');
const catalog=require('./protocol-filters.json');
const binding=(component,stream,iface)=>({component,stream,interface:iface});
const policy={streams:[{name:'control'},{name:'user'},{name:'ric'},{name:'p5',dissectors:['p5-decoder']},{name:'p7',dissectors:['p7-decoder']}],dissectors:[{name:'p5-decoder',protocol:'mmt_oai_p5'},{name:'p7-decoder',protocol:'mmt_oai_p7'}]};
const bindings=[binding('du','control','F1-C'),binding('du','user','F1-U'),binding('du','ric','E2'),binding('du','p5','nFAPI-P5'),binding('du','p7','nFAPI-P7'),binding('cp','control','NG-C'),binding('up','control','E1')];
const names=model=>[...new Set(model.presets.flatMap(p=>p.protocols))];
test('DU uses configured interfaces, never NGAP/E1AP from global presets',()=>{
 const protocols=names(scopedPresets(catalog,policy,bindings,'du'));
 for(const name of ['f1ap','nr-rrc','gtp','e2ap','mmt_oai_p5','mmt_oai_p7'])assert.ok(protocols.includes(name));
 for(const name of ['ngap','e1ap','nas-5gs','mac-nr','rlc-nr','pdcp-nr','nfapi'])assert.ok(!protocols.includes(name));
});
test('P5/P7 narrowing uses assigned decoder identity, not the global nfapi group',()=>{
 assert.deepEqual(names(scopedPresets(catalog,policy,bindings,'du','p5')).sort(),['mmt_oai_p5','sctp']);
 assert.deepEqual(names(scopedPresets(catalog,policy,bindings,'du','p7')).sort(),['mmt_oai_p7','udp']);
 assert.deepEqual(names(scopedPresets(catalog,policy,bindings,'du','missing')),[]);
});
test('CU and RIC protocol suggestions follow their exact connection bindings',()=>{
 assert.deepEqual(names(scopedPresets(catalog,policy,bindings,'cp','control')).sort(),['nas-5gs','ngap','sctp']);
 assert.deepEqual(names(scopedPresets(catalog,policy,bindings,'up','control')).sort(),['e1ap','sctp']);
 const ric=[binding('ric-1','ric','E2')];assert.deepEqual(names(scopedPresets(catalog,policy,ric,'ric-1')).filter(n=>['ngap','e1ap'].includes(n)),[]);
 assert.deepEqual(names(scopedPresets(catalog,null,bindings,'du')),[]);
});
test('arbitrary stream names/prose never infer an interface, fixtures supply explicit namespaces',()=>{
 const source={streams:[{name:'ngap',coverage:'NGAP',display_protocols:['f1ap']}],dissectors:[]};
 assert.deepEqual(names(scopedPresets(catalog,source,[],'owner','ngap')),['f1ap']);
 assert.deepEqual(names(scopedPresets(catalog,{streams:[{name:'ngap'}]},[],'owner')),[]);
});
test('expression completion keeps typed operators and never completes quoted values or comparisons',()=>{
 const options=[{value:'f1ap'},{value:'nr-rrc'},{value:'mmt_oai_p5'},{value:'f1ap.gNB_DU_UE_F1AP_ID'}];
 assert.deepEqual(expressionSuggestions('f1ap || nr',options).map(o=>o.value),['f1ap || nr-rrc']);
 assert.deepEqual(expressionSuggestions('(mmt_',options).map(o=>o.value),['(mmt_oai_p5']);
 assert.deepEqual(expressionSuggestions('f1ap && f1ap.g',options).map(o=>o.value),['f1ap && f1ap.gNB_DU_UE_F1AP_ID']);
 for(const value of ['f1ap.id == 2','f1ap.id == ','"mmt_','f1ap; '])assert.deepEqual(expressionSuggestions(value,options),[]);
});
test('observed fields are exact decoder names; unsafe suggestions remain text and refresh is stable',()=>{
 assert.deepEqual(observedTokens([{protocols:['f1ap'],fields:{'f1ap.id':['5'],'f1ap.id_raw':[],bad:[]}}]),['f1ap','f1ap.id']);
 const doc={createElement:()=>({})},list={dataset:{},count:0,replaceChildren(...children){this.children=children;this.count++;}};
 renderList(doc,list,[{value:'<unsafe>',label:'<label>'}]);renderList(doc,list,[{value:'<unsafe>',label:'<label>'}]);
 assert.equal(list.count,1);assert.equal(list.children[0].value,'<unsafe>');assert.equal(list.children[0].innerHTML,undefined);
});
