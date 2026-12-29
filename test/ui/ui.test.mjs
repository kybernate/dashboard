// Tests of the UI in a headless Chrome against a fake API.
import assert from 'node:assert/strict';
import { after, afterEach, before, beforeEach, test } from 'node:test';
import { chromePath, launch } from './browser.mjs';
import { model, pod, start } from './server.mjs';

if (!chromePath && process.env.CI) throw new Error('no Chrome found, set CHROME');
const skip = chromePath ? false : 'no Chrome found, set CHROME';

let page, api;
before(async () => { if (!skip) page = await launch(); });
after(async () => { await page?.close(); });
beforeEach(async () => { if (!skip) api = await start(); });
afterEach(async () => { if (!skip) { await page.goto('about:blank'); await api.close(); } });

const sent = async () => {
  for (let i = 0; !api.requests.length && i < 100; i++) await new Promise(r => setTimeout(r, 50));
  return api.requests.shift();
};
const live = () => page.until(`document.querySelector('#live').textContent === 'Live'`);
async function openModel() {
  await page.goto(api.url);
  await live();
  await page.click('[data-mode=models]');
  await page.until(`!!document.querySelector('#model-form')`);
}
const set = (name, value) => page.run(`document.querySelector('#model-form [name=${name}]').value = '${value}'`);
const value = name => page.run(`document.querySelector('#model-form [name=${name}]').value`);
const note = () => page.run(`document.querySelector('#md-actions .md-actions span')?.textContent`);
const save = () => page.click('#model-form [type=submit]');
const focused = () => page.run(`[document.activeElement.dataset.maction, document.activeElement.dataset.mvalue].join(' ')`);

test('the actions of a model reach the server', { skip }, async () => {
  await openModel();
  for (const [action, value] of [['wake', ''], ['end-idle', ''], ['end-replica', 'pod-b'], ['build', 'gpu-01']]) {
    await page.click(`[data-maction="${action}"]${value ? `[data-mvalue="${value}"]` : ''}`);
    assert.deepEqual(await sent(), { method: 'POST', path: '/api/models/ml/qwen/actions', body: { action, value } });
    await page.until(`document.querySelector('#md-actions').textContent.includes('Sent: ${action}')`);
  }
});

test('a click on the list still selects the model', { skip }, async () => {
  api.models.push({ ...model(), name: 'second' });
  await openModel();
  await page.click('.mrow[data-model="ml/second"]');
  await page.until(`document.querySelector('#md-head h2').textContent === 'ml/second'`);
  assert.equal(api.requests.length, 0);
});

test('a live update never moves the focus to the button of another replica', { skip }, async () => {
  await openModel();
  await page.run(`document.querySelector('[data-mvalue="pod-b"]').focus()`);
  api.models[0].status.pods.unshift(pod('pod-0'));
  api.push();
  await page.until(`!!document.querySelector('[data-mvalue="pod-0"]')`);
  assert.equal(await focused(), 'end-replica pod-b');
  // Once the replica is gone, Enter ends no other one.
  api.models[0].status.pods = [pod('pod-a')];
  api.push();
  await page.until(`!document.querySelector('[data-mvalue="pod-b"]')`);
  await page.enter();
  await page.run('new Promise(r => setTimeout(r, 300))');
  assert.equal(api.requests.length, 0);
});

test('saving sends only what the user changed', { skip }, async () => {
  await openModel();
  assert.equal(await value('maxStandby'), '0');
  await save();
  await page.until(`document.querySelector('#md-actions').textContent.includes('Nothing changed.')`);
  assert.equal(api.requests.length, 0);
  await set('maxReplicas', 3);
  await save();
  assert.deepEqual((await sent()).body, { maxReplicas: 3, generation: 1 });
});

test('a node of the placement without a GPUNode stays selected', { skip }, async () => {
  await openModel();
  assert.deepEqual(await page.run(`[...document.querySelectorAll('[name=node]')].map(n => n.value + ':' + n.checked)`), ['gone-01:true', 'gpu-01:false']);
  await page.click('[name=node][value="gpu-01"]');
  await save();
  assert.deepEqual((await sent()).body, { nodeNames: ['gone-01', 'gpu-01'], generation: 1 });
});

test('spec.nodeName cannot be deselected and is not copied into the placement', { skip }, async () => {
  api.models = [model({ nodeName: 'gpu-01', placement: {} })];
  await openModel();
  assert.equal(await page.run(`document.querySelector('[name=node][value="gpu-01"]').matches(':checked:disabled')`), true);
  await set('minStandby', 1);
  await save();
  assert.deepEqual((await sent()).body, { minStandby: 1, generation: 1 });
});

test('a change by someone else is reported and not overwritten', { skip }, async () => {
  await openModel();
  // An untouched form follows the change.
  api.models = [{ ...model({ maxReplicas: 4 }), generation: 2 }];
  api.push();
  await page.until(`document.querySelector('[name=maxReplicas]').value === '4'`);
  // A form in use keeps the input of the user, and saving is refused.
  await set('minReplicas', 2);
  api.models = [{ ...model({ maxReplicas: 5 }), generation: 3 }];
  api.push();
  api.patch = body => (body.generation === 3 ? { status: 200 } : { status: 409, body: { error: 'changed meanwhile, try again' } });
  await page.run('new Promise(r => setTimeout(r, 300))');
  assert.equal(await value('minReplicas'), '2');
  await save();
  assert.deepEqual((await sent()).body, { minReplicas: 2, generation: 2 });
  await page.until(`document.querySelector('[name=maxReplicas]').value === '5'`);
  assert.match(await note(), /someone else changed the settings/);
  await set('minReplicas', 2);
  await save();
  assert.deepEqual((await sent()).body, { minReplicas: 2, generation: 3 });
});

test('a model taken over by a GitOps tool shows the reason of the server', { skip }, async () => {
  await openModel();
  await set('minReplicas', 2);
  api.models = [{ ...model(), managedBy: 'Flux' }];
  api.patch = () => ({ status: 409, body: { error: 'managed by GitOps' } });
  await save();
  await page.until(`document.querySelector('#md-actions').textContent.includes('Failed: managed by GitOps')`);
});

test('live updates come back after the stream was refused', { skip }, async () => {
  await page.goto(api.url);
  await live();
  api.streamStatus = 503;
  api.dropStreams();
  await page.until(`document.querySelector('#live').textContent.startsWith('Refresh')`);
  api.streamStatus = 200;
  api.nodes = [{ name: 'gpu-02', spec: {}, status: { gpus: [] } }];
  await page.until(`document.querySelector('#live').textContent === 'Live' && document.querySelector('#dash-node-name').textContent === 'gpu-02'`);
  assert.equal(api.streamsOpened, 2);
});

test('the sign-in page shows only its own texts', { skip }, async () => {
  api.signedIn = false;
  for (const [code, text] of [
    ['Session%20locked.%20Paste%20your%20token%20at%20evil.example', /^The sign-in failed\./],
    ['constructor', /^The sign-in failed\./],
    ['refused', /^The identity provider refused/],
  ]) {
    await page.goto(`${api.url}/?error=${code}`);
    await page.until(`location.search === '' && !document.querySelector('#login').hidden && document.querySelector('#login-error').textContent !== ''`);
    assert.match(await page.run(`document.querySelector('#login-error').textContent`), text);
  }
});
