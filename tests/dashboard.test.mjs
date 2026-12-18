import {test} from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
const context=vm.createContext({});
vm.runInContext(fs.readFileSync(new URL('../cmd/server/web/dashboard.js',import.meta.url),'utf8')+';globalThis.dashboard = Dashboard;',context);
const d=context.dashboard;
test('canonical optional fields preserve zero, reject non-numbers and never invent telemetry',()=>{
 const sparse=d.normalize({powerWatts:0,swr:NaN,paCurrent:'27',tx:false,bandText:'20m',warnings:['HOT'],activeAlarms:['FAULT']});
 assert.equal(sparse.powerWatts,0);assert.equal(sparse.swr,null);assert.equal(sparse.paCurrent,null);assert.equal(sparse.temperatureC,null);assert.equal(sparse.tx,false);assert.equal(sparse.band,'20m');assert.equal(sparse.frequency,'--');assert.equal(sparse.warningsText[0],'HOT');assert.equal(sparse.alarmsText[0],'FAULT');
 assert.equal(d.number(null,2),'--');assert.equal(d.number(0,1,' A'),'0.0 A');assert.equal(d.normalize(null).powerWatts,null);
});
test('display profiles follow Node-RED gauge ranges with proportional model power',()=>{
 const cfg=d.models.default;
 const gauges=JSON.parse(fs.readFileSync(new URL('../docs/integrations/node-red-example-flow.json',import.meta.url))).filter(n=>n.type==='ui_gauge');
 for(const [label,keys] of [['Power W',['powerMax','powerWarn','powerAlarm']],['SWR',['swrMax','swrWarn','swrAlarm']],['PA Volts',['voltageMax','voltageWarn','voltageAlarm']],['PA Amps',['currentMax','currentWarn','currentAlarm']],['Temp Aux C',['tempMax','tempWarn','tempAlarm']]]) {
  const matches=gauges.filter(gauge=>gauge.label===label);
  assert.equal(matches.length,1,'expected one Node-RED gauge labeled '+label);
  const gauge=matches[0];
  for(const [i,field] of ['max','seg1','seg2'].entries()) assert.equal(cfg[keys[i]],Number(gauge[field]));
  if(label==='PA Volts') assert.equal(cfg.voltageMin,Number(gauge.min));
 }
 for(const [name,max,warn,alarm] of [['EXPERT 1.3K-FA',1300,520,1040],['EXPERT 1.5K-FA',1500,600,1200],['EXPERT 2K-FA',2000,800,1600]]) {
  const model=d.modelConfig(name);
  assert.equal(model.powerMax,max);assert.equal(model.powerWarn,warn);assert.equal(model.powerAlarm,alarm);
  assert.equal(model.powerTicks[0],0);assert.equal(model.powerTicks.at(-1),max);
  for(const key of ['swrMax','currentMax','voltageMax','tempMax']) assert.equal(model[key],cfg[key]);
 }
 assert.equal(d.modelConfig('Expert 2K-FA'),d.models['EXPERT 2K-FA']);assert.equal(d.modelConfig('unknown'),cfg);
 assert.equal(d.level(null,cfg.swrWarn,cfg.swrAlarm),'off');assert.equal(d.level(1.4,cfg.swrWarn,cfg.swrAlarm),'ok');assert.equal(d.level(1.5,cfg.swrWarn,cfg.swrAlarm),'warn');assert.equal(d.level(2,cfg.swrWarn,cfg.swrAlarm),'alarm');assert.equal(d.level(70,cfg.tempWarn,cfg.tempAlarm),'warn');assert.equal(d.level(85,cfg.tempWarn,cfg.tempAlarm),'alarm');
});
test('peak hold expires without fabricating a new maximum',()=>{
 const hold=d.peakHolder(1500);assert.equal(hold(.8,0),.8);assert.equal(hold(.3,1000),.8);assert.equal(hold(.3,1600),.3);
});
