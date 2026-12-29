// Real Chrome/HTTP integration checks. No npm install or browser dependency.
// Run a fixture server first; AMP_UI_URL defaults to http://127.0.0.1:18090.
import {spawn} from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import assert from 'node:assert/strict';
const base=process.env.AMP_UI_URL || 'http://127.0.0.1:18090';
const out=process.env.AMP_UI_SCREENSHOTS || path.join(os.tmpdir(),'amp-ui-browser');
fs.mkdirSync(out,{recursive:true});
const profile=fs.mkdtempSync(path.join(os.tmpdir(),'amp-ui-chrome-'));
const chrome=spawn(process.env.CHROME || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',['--headless=new','--no-sandbox','--hide-scrollbars','--remote-debugging-port=19230','--user-data-dir='+profile,'about:blank'],{stdio:'ignore'});
const wait=ms=>new Promise(r=>setTimeout(r,ms));
let ws;
try {
 await wait(1500);
 const tabs=await (await fetch('http://127.0.0.1:19230/json')).json();
 ws=new WebSocket(tabs.find(t=>t.type==='page').webSocketDebuggerUrl); await new Promise(r=>ws.onopen=r);
 let id=0; const pending=new Map(), exceptions=[], writes=[];let sockets=[];
 ws.onmessage=e=>{const m=JSON.parse(e.data);if(m.id){const p=pending.get(m.id);pending.delete(m.id);m.error?p.reject(m.error):p.resolve(m.result)}else if(m.method==='Runtime.exceptionThrown')exceptions.push(m.params.exceptionDetails);else if(m.method==='Network.requestWillBeSent'&&m.params.request.method!=='GET')writes.push(m.params.request);else if(m.method==='Network.webSocketCreated')sockets.push(m.params.url);};
 const call=(method,params={})=>new Promise((resolve,reject)=>{pending.set(++id,{resolve,reject});ws.send(JSON.stringify({id,method,params}))});
 const evalJS=async expression=>{const r=await call('Runtime.evaluate',{expression,awaitPromise:true,returnByValue:true});assert.equal(r.exceptionDetails,undefined,JSON.stringify(r.exceptionDetails));return r.result.value;};
 await call('Runtime.enable');await call('Page.enable');await call('Network.enable');
 const navigate=async(q,w=1180,h=820)=>{sockets=[];await call('Emulation.setDeviceMetricsOverride',{width:w,height:h,deviceScaleFactor:1,mobile:false});await call('Page.navigate',{url:base+'/'+q});await wait(1100);};
 const screenshot=async name=>{const im=await call('Page.captureScreenshot',{format:'png'});fs.writeFileSync(path.join(out,name+'.png'),Buffer.from(im.data,'base64'));};
 await navigate('?kiosk=1&layout=classic');assert.equal(await evalJS('currentLayout()'),'classic');
 await navigate('');await evalJS("localStorage.clear();localStorage.setItem('expertAmpLayout','operator');localStorage.setItem('expertAmpNight','false')");
 await evalJS(`menuDebugReport = {complete:true}; menuDebugUploadDisabledReason = 'Diagnostic report uploads are disabled by the operator (menuReportUploadsEnabled=false). Local downloads remain available.'; document.getElementById('menu-debug-upload-consent').checked = true; updateMenuDebugUploadControls(); setMenuDebugBusy(false);`);
 assert.equal(await evalJS("document.getElementById('menu-debug-upload-report').disabled"),true);
 assert.equal(await evalJS("document.getElementById('menu-debug-upload-consent').disabled && !document.getElementById('menu-debug-upload-consent').checked"),true);
 assert.equal(await evalJS("!document.getElementById('menu-debug-upload-disabled').hidden && document.getElementById('menu-debug-upload-disabled').textContent.includes('Local downloads remain available')"),true);
 assert.equal(await evalJS("document.getElementById('menu-debug-download-report').disabled"),false);
 await evalJS("menuDebugUploadDisabledReason = ''; document.getElementById('menu-debug-upload-consent').checked = true; updateMenuDebugUploadControls()");
 assert.equal(await evalJS("document.getElementById('menu-debug-upload-report').disabled"),false);
 console.log('PASS: diagnostic opt-out disables upload and consent with an explanation, not local downloads; re-enable still needs report consent');
 for(const layout of ['panel','operator','classic','glance','strip']) {
  await navigate('?layout='+layout+'&kiosk=1');
  assert.equal(await evalJS('currentLayout()'),layout);
  assert.equal(await evalJS("localStorage.getItem('expertAmpLayout')"),'operator');
  assert.equal(await evalJS("['.page-header','.tab-nav','#view-settings','#setup'].every(s=>getComputedStyle(document.querySelector(s)).display==='none')"),true);
  assert.equal(await evalJS(`getComputedStyle(document.querySelector('#layout-${layout}')).display !== 'none'`),true);
  assert.equal(sockets.filter(x=>x.endsWith('/api/v1/status/ws')).length,1);
  assert.equal(sockets.filter(x=>x.endsWith('/api/v1/display/ws')).length,1);
 }
 console.log('PASS: kiosk is orthogonal to all five layouts; URL layout preserves saved preference; one status/display socket each');
 const sample={modelName:'EXPERT 1.3K-FA',operatingState:'operate',tx:true,band:'20m',frequency:'14.074',input:'1',antenna:'1',outputLevel:'HIGH',powerWatts:1020,swr:1.34,antennaSwr:1.31,paSupplyVoltage:48.6,paCurrent:27.4,temperatureC:46,temperatureLowerC:41,temperatureCombinerC:38,warningsText:[],alarmsText:[],recentContact:true};
 const publish=async s=>{await evalJS(`updateStatusIndicators({lastContactAt:new Date().toISOString(),...${JSON.stringify(s)}})`);await wait(400);};
 for(const layout of ['classic','glance','strip']) {
  await navigate('?layout='+layout+'&kiosk=1',layout==='strip'?1100:1180,layout==='strip'?72:820);
  await publish(sample);
  assert.equal(await evalJS(`document.querySelector('#layout-${layout} .dashboard-skin').classList.contains('stale')`),false);
  assert.equal(await evalJS(`document.querySelector('#layout-${layout}').innerText.includes('1020')`),true);
  assert.equal(await evalJS(`document.querySelector('#${layout}-tx').classList.contains('on')`),true);
  assert.equal(await evalJS(`document.querySelector('#${layout}-operate').classList.contains('on')`),true,'canonical lowercase operate must light the OPR/OPERATE lamp');
  assert.equal(await evalJS('document.documentElement.scrollWidth<=innerWidth'),true);
  if(layout==='classic')assert.equal(await evalJS("(()=>{const ids=[...document.querySelectorAll('#layout-classic svg [id]')].map(e=>e.id);return new Set(ids).size===ids.length})()"),true);
  await screenshot(layout+'-live-kiosk');
  for(const [modelName,max,warn,alarm] of [['EXPERT 1.3K-FA',1300,520,1040],['EXPERT 1.5K-FA',1500,600,1200],['EXPERT 2K-FA',2000,800,1600]]) {
   await publish({...sample,modelName,powerWatts:max/2,paCurrent:25,temperatureC:70});
   if(layout==='classic') {
    assert.equal(await evalJS("[...document.querySelectorAll('#classic-m-power .m-lbl')].at(-1).textContent"),String(max));
    assert.equal(await evalJS("document.querySelectorAll('#layout-classic .meter-band').length"),12);
   } else {
    assert.equal(await evalJS("document.getElementById('"+layout+"-pwr-fill').style.width"),'50%');
    assert.equal(await evalJS("document.getElementById('"+layout+"-pwr-fill').style.background"),'var(--warn)');
    assert.equal(await evalJS("document.getElementById('"+layout+"-id').className"),'lvl-warn');
    assert.equal(await evalJS("document.getElementById('"+layout+"-vpa').className"),'lvl-warn');
   }
   await screenshot(layout+'-'+max+'W-mid');
   for(const [powerWatts,color] of [[warn-1,'ok'],[warn,'warn'],[alarm,'alarm']]) {
    await publish({...sample,modelName,powerWatts,paCurrent:35,temperatureC:85,paSupplyVoltage:52});
    if(layout!=='classic') {
     assert.equal(await evalJS("document.getElementById('"+layout+"-pwr-fill').style.background"),'var(--'+color+')');
     for(const field of ['id','vpa','temp']) assert.equal(await evalJS("document.getElementById('"+layout+"-"+field+"').className"),'lvl-alarm');
    }
   }
   if(layout==='glance') {
    assert.equal(await evalJS("[...document.querySelectorAll('#layout-glance .power .scale span')].at(-1).textContent"),String(max));
    assert.equal(await evalJS("document.querySelector('#layout-glance .redzone').style.left"),'80%');
   }
   await screenshot(layout+'-'+max+'W-high');
  }
  await publish(sample);
  for (const lastContactAt of ['2000-01-01T00:00:00Z','2099-01-01T00:00:00Z']) {
    await publish({...sample,lastContactAt});
    assert.equal(await evalJS(`document.querySelector('#layout-${layout} .dashboard-skin').classList.contains('stale')`),false,'server/browser clock skew must not override recentContact');
  }
  await evalJS('lastStatusReceivedAt=performance.now()-6000');await wait(100);
  assert.equal(await evalJS(`document.querySelector('#layout-${layout} .dashboard-skin').classList.contains('stale')`),true,'frozen open websocket must become stale on local elapsed time');
  await evalJS(`window.freshProbeCalls=0;window.originalFetch=fetch;fetch=async(url,options)=>url==='/api/v1/status' ? (freshProbeCalls++,Response.json({success:true,data:{...${JSON.stringify(sample)},lastContactAt:new Date().toISOString()}})) : originalFetch(url,options);lastStatusReceivedAt=performance.now()-6000`);
  await wait(2300);
  assert.equal(await evalJS('freshProbeCalls>0'),true,'quiet changed-only websocket requires shared REST contact probe');
  assert.equal(await evalJS(`document.querySelector('#layout-${layout} .dashboard-skin').classList.contains('stale')`),false,'fresh REST contact must recover a silent open websocket');
  await evalJS('fetch=originalFetch');
  await publish({...sample,modelName:'Expert 2K-FA'});
  assert.equal(await evalJS(`document.querySelector('#layout-${layout} .dashboard-skin').classList.contains('stale')`),false);
  if(layout==='classic')assert.equal(await evalJS("(()=>{const ids=[...document.querySelectorAll('#layout-classic svg [id]')].map(e=>e.id);return new Set(ids).size===ids.length})()"),true);

  await publish({...sample,swr:2.31,temperatureC:71,warningsText:['SWR ANTENNA'],alarmsText:['TEST ALARM']});
  assert.equal(await evalJS(`document.querySelector('#layout-${layout} .faults').innerText.includes('TEST ALARM')`),true);
  assert.equal(await evalJS(`document.querySelector('#${layout}-warn').classList.contains('on')`),true);
  await screenshot(layout+'-alarm');
  await publish({tx:false,powerWatts:0,paCurrent:0,recentContact:true});
  assert.equal(await evalJS(`document.querySelector('#layout-${layout}').innerText.includes('--')`),true);
  assert.equal(await evalJS(`document.querySelector('#${layout}-tx').classList.contains('on')`),false);
  await publish(null);
  assert.equal(await evalJS(`document.querySelector('#layout-${layout} .dashboard-skin').classList.contains('stale')`),true);
  await screenshot(layout+'-missing');
  await publish(sample);
  await evalJS("lastStatusReceivedAt=-Infinity;statusSocket.close();statusSocket=null;fetch=()=>Promise.reject(new Error('test offline'))");
  await wait(300);
  assert.equal(await evalJS(`document.querySelector('#layout-${layout} .dashboard-skin').classList.contains('stale')`),true);
 }
 console.log('PASS: numeric/zero/missing states, TX/RX, alarms, clock-skew independence, frozen-open/disconnected stale states, model switching, unique Classic gradients and compact Strip fit');
 await navigate('?layout=operator&kiosk=1');
 for(const [modelName,powerWatts] of [['EXPERT 1.3K-FA',650],['EXPERT 1.5K-FA',750],['EXPERT 2K-FA',1000]]) {
  await publish({...sample,modelName,powerWatts,swr:3,paCurrent:60,temperatureC:120});
  assert.equal(await evalJS("document.getElementById('op-power-fill').style.getPropertyValue('--meter-fill')"),'50%');
  for(const field of ['swr','amps','temp-main']) assert.equal(await evalJS("document.getElementById('op-"+field+"-fill').style.getPropertyValue('--meter-fill')"),'100%');
 }
 console.log('PASS: model-specific power scales, Node-RED bands and shared Operator ranges');
 await navigate('');
 await evalJS("switchTab('settings')");
 for(const line of ['dtr','rts']) {
  assert.equal(await evalJS(`document.getElementById('s-assert-${line}').checked`),false,'new config must leave '+line+' off');
  assert.match(await evalJS(`document.querySelector('label[for="s-assert-${line}"]').textContent`),/default off/);
 }
 console.log('PASS: Settings loads default-off DTR/RTS with explicit labels');
 await navigate('?layout=classic&night=1');assert.equal(await evalJS("document.documentElement.classList.contains('night')"),true);assert.equal(await evalJS("localStorage.getItem('expertAmpNight')"),'false');await publish(sample);await screenshot('classic-live-night');
 await evalJS("switchTab('settings');document.getElementById('s-layout').value='strip';document.getElementById('s-night').checked=true;document.getElementById('save-display-prefs').click()");
 assert.equal(await evalJS("localStorage.getItem('expertAmpLayout')"),'strip');assert.equal(await evalJS('currentLayout()'),'classic');
 await navigate('?night=0');assert.equal(await evalJS('currentLayout()'),'strip');assert.equal(await evalJS("document.documentElement.classList.contains('night')"),false);assert.equal(await evalJS("localStorage.getItem('expertAmpNight')"),'true');
 await navigate('');assert.equal(await evalJS("document.documentElement.classList.contains('night')"),true);
 console.log('PASS: night URL overrides and local Settings persistence remain independent');
 assert.equal(writes.length,0,'display-only layouts or browser-local Settings sent a write');assert.equal(exceptions.length,0,JSON.stringify(exceptions));
 console.log('PASS: zero HTTP writes, zero uncaught browser exceptions');
 const initialPolicy = (await (await fetch(base+'/api/v1/settings')).json()).data.settings.menuReportUploadsEnabled;
 try {
  await navigate('');
  await evalJS("switchTab('settings'); loadSettingsPage()");
  for (const enabled of [false,true]) {
   await evalJS(`document.getElementById('s-menu-report-uploads-enabled').checked=${enabled};document.getElementById('save-advanced').click()`);
   await wait(500);
   const saved = await (await fetch(base+'/api/v1/settings')).json();
   assert.equal(saved.data.settings.menuReportUploadsEnabled,enabled);
   await evalJS('loadSettingsPage()');
   assert.equal(await evalJS("document.getElementById('s-menu-report-uploads-enabled').checked"),enabled);
   if (!enabled) assert.equal(await evalJS("!document.getElementById('menu-debug-upload-disabled').hidden"),true);
  }
  assert.equal(exceptions.length,0,JSON.stringify(exceptions));
  console.log('PASS: dashboard Settings saves and reloads diagnostic upload policy through the real API');
 } finally {
  await fetch(base+'/api/v1/settings',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({menuReportUploadsEnabled:initialPolicy})});
 }
 await call('Browser.close');
} finally {if(ws)ws.close();chrome.kill();await wait(200);fs.rmSync(profile,{recursive:true,force:true});}
