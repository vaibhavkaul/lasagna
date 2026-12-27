// Optional browser fixture for the checked-in web bundle. Requires Chrome
// and playwright-core (>= 1.48) on NODE_PATH. No running daemon or credentials.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require('playwright-core');
const dist = process.env.LASAGNA_WEB_DIST || path.resolve(__dirname, '../internal/web/dist');

async function check(browser, agent, width) {
  const page = await browser.newPage({ viewport: { width, height: 760 } });
  page.setDefaultTimeout(4000);

  try {
    const work = {
      id: 'fixture', summary: 'Screenshot fixture', agent, native_chat: agent !== 'claude',
      status: 'running', agent_session_id: 'session', folder: '/fixture/Example work', repos: [],
    };
    const uploads = [];
    let fail = true;
    await page.route('**/*', async route => {
      const { pathname, searchParams } = new URL(route.request().url());
      if (pathname === '/' || pathname.startsWith('/app/')) {
        return route.fulfill({ path: path.join(dist, pathname === '/' ? 'index.html' : path.basename(pathname)) });
      }
      if (pathname === '/works/fixture/attachments') {
        uploads.push(searchParams.get('name'));
        return fail ? route.fulfill({ status: 413, body: 'Fixture attachment failed' })
          : route.fulfill({ json: { path: 'attachments/1-test-image.png' } });
      }
      const responses = {
        '/web/me': {}, '/works/fixture/chat': { items: [] }, '/teammates': { teammates: [] },
        '/workflows': { on: 120, workflows: [] },
      };
      return route.fulfill({ json: responses[pathname] ?? [] });
    });
    let push;
    await page.routeWebSocket('**/*', ws => {
      push = event => ws.send(JSON.stringify(event));
      push({ type: 'snapshot', works: [work] });
    });

    await page.goto('http://lasagna.test/#work=fixture');
    const composer = page.locator('#composer');
    const attachment = page.getByLabel('Attach an image', { exact: true });
    await composer.fill('Retain this draft');
    assert.equal(await attachment.getAttribute('accept'), 'image/png,image/jpeg,image/gif,image/webp');

    const pdf = { name: 'example.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF') };
    await attachment.setInputFiles(pdf);
    await page.getByText('Only PNG, JPEG, GIF and WebP images can be attached.', { exact: true }).waitFor();
    assert.deepEqual(uploads, []);

    const png = { name: 'test image.png', mimeType: 'image/png', buffer: Buffer.from('iVBORw0KGgo=', 'base64') };
    await attachment.setInputFiles(png);
    await page.getByText('Fixture attachment failed', { exact: true }).waitFor();
    assert.equal(await composer.inputValue(), 'Retain this draft');

    fail = false;
    await attachment.setInputFiles(png);
    await page.waitForFunction(() => document.querySelector('#composer').value.endsWith('attachments/1-test-image.png '));
    assert.equal(await composer.inputValue(), 'Retain this draft /fixture/Example work/attachments/1-test-image.png ');
    assert.deepEqual(uploads, ['test image.png', 'test image.png']);
    if (work.native_chat) {
      const chat = { type: 'chat', id: work.id };
      const row = { id: 'session:1:0', kind: 'user', text: 'Old message' };
      const ghost = { ...row, id: 'session:2:0', text: 'Ghost message' };
      push({ ...chat, items: [row, ghost] });
      await page.getByText(ghost.text, { exact: true }).waitFor();
      const native_reset = { session: 'session', cursor: '' };
      push({ ...chat, native_reset, items: [{ ...row, text: 'New message' }] });
      const fresh = page.getByText('New message', { exact: true });
      await fresh.waitFor();
      assert.equal(await page.getByText(ghost.text, { exact: true }).count(), 0);
      push({ ...chat, native_reset });
      await fresh.waitFor({ state: 'detached' });
      assert.ok((await composer.inputValue()).startsWith('Retain this draft'));
    }
    console.log('Passed', { agent, width });
  } finally {
    await page.close();
  }
}

(async () => {
  const browser = await chromium.launch({ channel: 'chrome' });
  try {
    for (const [agent, width] of [['claude', 1280], ['codex', 1280], ['muse', 320]]) {
      await check(browser, agent, width);
    }
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
