// Optional browser smoke test for the checked-in web bundle. Requires Chrome
// and playwright-core (>= 1.48) on NODE_PATH. No running daemon or credentials.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require('playwright-core');
const dist = path.resolve(__dirname, '../internal/web/dist');
const long = 'a-very-long-name-for-testing-overflows-without-breaks';
const completed = [
  { id: 'one', agent: 'muse', summary: 'Investigate retries', completed: 1750200000 },
  { id: 'two', agent: 'codex', summary: 'Ship retries', completed: 1750100000,
    linked_prs: [{ number: 17, url: 'https://example.org/pull/17' }],
    tickets: [{ key: 'APP-20', url: 'https://example.org/ticket/20' }],
    links: [{ title: 'Spec', url: 'https://example.org/spec' }, { title: 'Unsafe', url: 'javascript:alert(1)' }] },
  { id: 'three', agent: 'agy', summary: 'Terminal work' },
  { id: 'cloud:four', agent: 'codex', summary: long },
].map(w => ({ ...w, status: 'completed' }));

async function check(browser, width, side) {
  const page = await browser.newPage({ viewport: { width, height: 760 }, hasTouch: width < 850 });
  page.setDefaultTimeout(4000);
  const errors = [], transcripts = [];
  page.on('pageerror', e => errors.push(e.message));
  await page.addInitScript(s => localStorage.setItem('lasagna.sideWidth', String(s)), side);
  await page.route('**/*', route => {
    const req = route.request();
    const { pathname, searchParams } = new URL(req.url());
    if (pathname === '/' || pathname.startsWith('/app/')) {
      return route.fulfill({ path: path.join(dist, pathname === '/' ? 'index.html' : path.basename(pathname)) });
    }
    if (req.method() !== 'GET') errors.push(req.method() + ' ' + pathname);
    if (pathname.endsWith('/chat')) {
      transcripts.push(pathname);
      const earlier = searchParams.has('after');
      return route.fulfill({ json: earlier
        ? { items: [{ id: 'a', kind: 'user', text: 'Earlier question' }] }
        : { items: [{ id: 'b', kind: 'assistant', markdown: 'Saved reply' }], cursor: 'b' } });
    }
    const responses = {
      '/web/me': {}, '/works': completed, '/workflows': { on: 120, workflows: [] },
      '/teammates': { teammates: [] }, '/machines': [{ this: true, online: true, name: 'This Mac', stats: { room: 4 } }],
    };
    return route.fulfill({ json: responses[pathname] ?? [] });
  });
  await page.routeWebSocket('**/*', ws => ws.send(JSON.stringify({ type: 'snapshot', works: [] })));
  await page.goto('http://lasagna.test/');
  const nav = page.locator('.side-foot button');
  const open = async title => {
    if (width >= 700 && width < 1100) await page.getByLabel('Show works', { exact: true }).click();
    await nav.filter({ hasText: title }).click();
    await page.locator('.workspace-page').waitFor();
  };
  await open('Completed');
  assert.deepEqual(await nav.evaluateAll(rows => rows.map(b => b.title.split(':')[0])),
    ['Completed', 'Workflows', 'Machines', 'Review profiles', 'Settings']);
  if (width >= 1100) assert(await nav.evaluateAll(rows => rows.every((b, i) =>
    b.scrollWidth <= b.clientWidth && (!i || rows[i - 1].getBoundingClientRect().bottom <= b.getBoundingClientRect().top))));
  const list = page.locator('.completed-row');
  await list.first().waitFor();
  assert.equal(await list.count(), 4);
  const search = page.getByPlaceholder('Search completed');
  await search.fill('investigate');
  await search.press('Enter');
  await page.getByText('Saved reply').waitFor();
  await page.getByText('Load older messages').click();
  await page.getByText('Earlier question').waitFor();
  await page.keyboard.press('Escape');
  assert.equal(await search.inputValue(), 'investigate');
  assert.equal(await page.evaluate(() => document.activeElement?.id), 'completed-one');
  await search.fill('');
  assert.equal(await search.inputValue(), '');
  await page.locator('.completed-filters button').filter({ hasText: 'Has PR' }).click();
  await list.getByText('Ship retries').click();
  assert.equal(await page.locator('.completed-links a').count(), 3);
  await page.getByText('Back to Completed', { exact: false }).click();
  assert.equal(await list.count(), 1);
  await page.locator('.completed-filters button').filter({ hasText: 'No links' }).click();
  await list.getByText('Terminal work').click();
  await page.getByText(/Antigravity runs in Terminal/).waitFor();
  await page.keyboard.press('Escape');
  await list.getByText(long).click();
  await page.getByText(/stored on the machine/).waitFor();
  assert.deepEqual(transcripts, ['/works/one/chat', '/works/one/chat', '/works/two/chat']);
  await page.keyboard.press('Escape');
  await page.keyboard.press('Escape');
  for (const title of ['Workflows', 'Machines', 'Review profiles', 'Settings']) {
    await open(title);
    await page.locator('.workspace-page .set-head button').click();
    await page.locator('.workspace-page').waitFor({ state: 'hidden' });
  }
  assert.deepEqual(errors, []);
  await page.close();
  console.log('Passed', { width, side });
}

(async () => {
  const browser = await chromium.launch({ channel: 'chrome' });
  try {
    for (const [width, side] of [[1280, 300], [1100, 440], [1150, 220], [700, 300], [320, 300]]) {
      await check(browser, width, side);
    }
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
