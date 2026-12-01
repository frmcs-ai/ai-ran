const {test}=require('node:test');const assert=require('node:assert/strict');
const {candidates,atEnd,acceptKey,editable}=require('./field-completion.js');
const field=(value='',extra={})=>({tagName:'INPUT',type:'text',value,selectionStart:value.length,selectionEnd:value.length,...extra});
test('explicit example accepts empty or matching prefix, never replaces unrelated input',()=>{
 assert.equal(candidates('',[],'ngap || e1ap || nr-rrc')[0].value,'ngap || e1ap || nr-rrc');
 assert.equal(candidates('ngap || e',[],'ngap || e1ap || nr-rrc').length,1);
 assert.equal(candidates('f1ap',[],'ngap || e1ap || nr-rrc').length,0);
 assert.deepEqual(candidates('',[]),[]);assert.equal(candidates('ngap',[],'ngap').length,0);
});
test('configured/observed datalist values only; disabled and duplicate values excluded',()=>{
 const values=[{value:'rrc.fsm'},{value:'rrc.fsm'},{value:'rrc.security'},{value:'rrc.hidden',disabled:true},{value:'ngap'}];
 assert.deepEqual(candidates('RRC.',values).map(c=>c.value),['rrc.fsm','rrc.security']);
 assert.deepEqual(candidates('rrc.',[]),[]);
});
test('Tab and Right Arrow accept only an available suggestion at end of input',()=>{
 for(const key of ['Tab','ArrowRight'])assert.equal(acceptKey({key},field('n'),true),true);
 for(const key of ['Tab','ArrowRight'])assert.equal(acceptKey({key},field('n'),false),false);
 for(const key of ['Enter','ArrowLeft','Home','Delete'])assert.equal(acceptKey({key},field('n'),true),false);
 assert.equal(atEnd(field('abc',{selectionStart:1,selectionEnd:1})),false);
 assert.equal(atEnd(field('abc',{selectionStart:0,selectionEnd:3})),false);
});
test('preserves Shift-Tab, modified keys, IME, readonly and password fields',()=>{
 for(const attr of ['shiftKey','ctrlKey','metaKey','altKey','isComposing','defaultPrevented'])assert.equal(acceptKey({key:'Tab',[attr]:true},field('n'),true),false);
 assert.equal(acceptKey({key:'Tab',keyCode:229},field(),true),false);
 for(const type of ['password','hidden','file','checkbox','date'])assert.equal(editable(field('',{type})),false);
 for(const attr of ['disabled','readOnly'])assert.equal(acceptKey({key:'Tab'},field('',{[attr]:true}),true),false);
});
test('number inputs without caret APIs accept only when empty; textareas require caret end',()=>{
 assert.equal(acceptKey({key:'Tab'},field('',{type:'number',selectionStart:null,selectionEnd:null}),true),true);
 assert.equal(acceptKey({key:'Tab'},field('1',{type:'number',selectionStart:null,selectionEnd:null}),true),false);
 assert.equal(acceptKey({key:'ArrowRight'},field('x',{tagName:'TEXTAREA'}),true),true);
});
