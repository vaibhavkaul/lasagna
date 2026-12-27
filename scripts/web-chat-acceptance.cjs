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
      status: 'running', agent_session_id: agent === 'codex' ? '' : 'session', folder: '/fixture/Example work', repos: [],
    };
    const uploads = [];
    const actions = [];
    const sends = [];
    let polls = 0;
    let interaction = agent === 'codex'
      ? { state: 'waiting', kind: 'permission', title: 'Review setup', seen: 'setup', actions: [{ key: 'continue', label: 'Continue setup' }] }
      : { state: 'idle' };
    const picker = {
      state: 'waiting', kind: 'picker', title: 'Choose a model', seen: 'model',
      actions: [...Array.from({ length: 20 }, (_, i) => ({ key: 'model-' + i, label: 'Alternative model ' + (i + 1) })),
        { key: 'next', label: 'Fixture model', selected: false }, { key: 'cancel', label: 'Cancel' }],
    };
    const effort = {
      state: 'waiting', kind: 'picker', title: 'Choose model effort', seen: 'effort',
      actions: [{ key: 'high', label: 'High' }, { key: 'cancel', label: 'Cancel' }],
    };
    const question = {
      state: 'waiting', kind: 'question', title: 'Choose sources', seen: 'sources', input: 'Other sources',
      actions: [{ key: 'logs', label: 'Logs', selected: false }, { key: 'notes', label: 'Notes', selected: false },
        { key: 'submit', label: 'Submit selections' }, { key: 'cancel', label: 'Cancel' }],
    };
    let fail = true;
    let push;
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
      if (pathname === '/works/fixture/send') {
        const send = route.request().postDataJSON();
        sends.push(send);
        if (send.text === '/status') interaction = { state: 'idle', kind: 'command', title: '/status', body: 'Context 42%\nModel fixture', status: 'Plan mode' };
        else if (send.text === '/model') interaction = picker;
        else return route.fulfill({ status: 202, json: { queued: 'q1' } });
        return route.fulfill({ json: { terminal: true } });
      }
      if (pathname === '/works/fixture/interaction') {
        if (route.request().method() === 'GET') {
          polls++;
          return route.fulfill({ json: interaction });
        }
        const response = route.request().postDataJSON();
        actions.push(response);
        if (response.seen === 'expired') {
          interaction = question;
          return route.fulfill({ status: 409, body: 'Expired' });
        }
        assert.equal(response.seen, interaction.seen);
        switch (response.action) {
          case 'continue':
            interaction = { state: 'idle' };
            work.agent_session_id = 'session';
            push({ type: 'updated', work });
            break;
          case 'next': interaction = effort; break;
          case 'high': interaction = { state: 'done', status: 'Fixture model · High' }; break;
          case 'logs':
          case 'notes':
            interaction = { ...interaction, actions: interaction.actions.map(a =>
              a.key === response.action ? { ...a, selected: !a.selected } : a) };
            break;
          case 'review':
            interaction = { ...interaction, seen: 'changes', body: 'src/demo.ts\n+ fixture change' };
            break;
          case 'approve':
          case 'deny':
          case 'stop':
          case 'cancel':
          case 'submit':
          case 'text':
            interaction = { state: 'done' };
            break;
          default: throw new Error('Unexpected action ' + response.action);
        }
        return route.fulfill({ json: interaction });
      }
      const responses = {
        '/web/me': {}, '/works/fixture/chat': { items: [] }, '/teammates': { teammates: [] },
        '/workflows': { on: 120, workflows: [] },
      };
      return route.fulfill({ json: responses[pathname] ?? [] });
    });
    await page.routeWebSocket('**/*', ws => {
      push = event => ws.send(JSON.stringify(event));
      push({ type: 'snapshot', works: [work] });
    });

    await page.goto('http://lasagna.test/#work=fixture');
    const composer = page.locator('#composer');
    const attachment = page.getByLabel('Attach an image', { exact: true });
    const panel = page.getByRole('region', { name: 'Agent interaction' });
    const button = name => panel.getByRole('button', { name, exact: true });
    if (agent === 'codex') {
      await button('Continue setup').waitFor();
      assert.ok(await composer.isDisabled());
      await button('Continue setup').click();
      assert.deepEqual(actions.at(-1), { seen: 'setup', action: 'continue' });
    }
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

      const send = async text => {
        await composer.fill(text);
        await page.getByRole('button', { name: 'Send', exact: true }).click();
      };
      await send('/status');
      await panel.getByText('/status', { exact: true }).waitFor();
      assert.equal(await panel.locator('pre').textContent(), 'Context 42%\nModel fixture');
      await panel.getByText('Plan mode').waitFor();
      assert.equal(await page.getByRole('button', { name: 'Rich Text' }).getAttribute('aria-pressed'), 'true');
      await send('/model');
      await button('Fixture model').waitFor();
      if (width === 320) assert.ok(await panel.evaluate(el => el.scrollHeight > el.clientHeight));
      await button('Fixture model').click();
      await button('High').click();
      await panel.getByText('Fixture model · High').waitFor();
      assert.deepEqual(actions.slice(-2), [{ seen: 'model', action: 'next' }, { seen: 'effort', action: 'high' }]);

      interaction = { ...question, seen: 'expired' };
      await button('Logs').click();
      await panel.getByRole('alert').getByText('This prompt changed or expired.', { exact: false }).waitFor();
      await button('Logs').click();
      await page.waitForFunction(() => document.querySelector('.interaction-actions [aria-pressed="true"]')?.textContent === 'Logs');
      await button('Notes').click();
      await button('Submit selections').click();
      await panel.getByText('Done', { exact: true }).waitFor();
      assert.deepEqual(actions.slice(-3), ['logs', 'notes', 'submit'].map(action => ({ seen: 'sources', action })));

      interaction = question;
      await send('Queue this while the question is open');
      await page.getByText('Queued', { exact: true }).waitFor();
      assert.equal(sends.at(-1).queue_if_busy, true);
      await panel.getByRole('textbox', { name: 'Other sources' }).fill('Use the test reports');
      await button('Reply').click();
      await panel.getByText('Done', { exact: true }).waitFor();
      assert.deepEqual(actions.at(-1), { seen: 'sources', action: 'text', text: 'Use the test reports' });

      interaction = { state: 'waiting', kind: 'permission', title: 'Apply changes?', seen: 'permission',
        actions: [{ key: 'approve', label: 'Approve once' }, { key: 'deny', label: 'Deny' }, { key: 'review', label: 'Review changes' }] };
      await button('Review changes').click();
      await panel.getByText('+ fixture change', { exact: false }).waitFor();
      await button('Deny').click();
      await panel.getByText('Done', { exact: true }).waitFor();
      assert.deepEqual(actions.slice(-2), [{ seen: 'permission', action: 'review' }, { seen: 'changes', action: 'deny' }]);

      interaction = { state: 'working' };
      await panel.getByText('Thinking', { exact: true }).waitFor();
      const calls = [{
        tool: 'Bash', summary: 'fixture command', running: true, ok: false, at: new Date().toISOString(),
        detail: '<img src=x onerror=alert(1)>', links: ['https://example.test/artifact', 'javascript:alert(1)', '/private'],
      }];
      const tool = { id: 'session:9:0', kind: 'tools', calls };
      push({ ...chat, items: [tool] });
      await panel.getByText('Running tools', { exact: true }).waitFor();
      await page.getByLabel('Bash details').click();
      assert.match(await page.locator('.call-detail-text').textContent(), /<img src=x/);
      assert.equal(await page.locator('.call-detail-text img').count(), 0);
      assert.deepEqual(await page.locator('.call-links a').evaluateAll(as => as.map(a => a.getAttribute('href'))), ['https://example.test/artifact']);

      push({ ...chat, items: [
        { ...tool, calls: [{ ...calls[0], running: false, exit_code: 7 }] },
        { id: 'session:10:0', kind: 'tools', calls: [
          { tool: 'Bash', summary: 'Finished background task', background: true, ok: true, exit_code: 0 },
          { tool: 'Bash', summary: 'Exit status unavailable', background: true, ok: false },
        ] },
      ] });
      const failed = page.locator('.tools').filter({ has: page.getByRole('button', { name: /^Failed/ }) });
      await failed.getByRole('button', { name: /^Failed/ }).click();
      await failed.getByLabel('Bash details').click();
      await failed.getByText('Exit code 7', { exact: true }).waitFor();
      const background = page.locator('.tools').filter({ has: page.getByRole('button', { name: /^Exit status unavailable/ }) });
      await background.getByRole('button', { name: /^Exit status unavailable/ }).click();
      assert.equal(await background.getByRole('img', { name: 'Failed' }).count(), 0);
      await background.getByRole('img', { name: 'Outcome unknown' }).waitFor();
      const jobDetails = background.getByLabel('Bash details');
      await jobDetails.first().click();
      await jobDetails.last().click();
      await background.getByText('Exit code 0', { exact: true }).waitFor();
      assert.equal(await background.locator('details[open]').getByText('Background task', { exact: true }).count(), 2);
      await background.locator('details[open]').getByText('Exit status unavailable', { exact: true }).waitFor();

      const handoffCall = { id: 'exec:fixture', tool: 'Bash', summary: 'Returned from shell', ok: true, exit_code: 0 };
      const handoff = { id: 'session:11:0', kind: 'tools', calls: [handoffCall] };
      push({ ...chat, items: [handoff] });
      const handoffGroup = page.locator('.tools').nth(2);
      await handoffGroup.getByRole('button', { name: 'Ran 1 shell command' }).waitFor();
      const running = { ...handoff, calls: [{
        id: handoffCall.id, tool: 'Bash', summary: 'Fixture running in background', ok: false, running: true, background: true,
      }] };
      push({ ...chat, items: [running] });
      const runningGroup = handoffGroup.getByRole('button', { name: /Running Bash.*Background/ });
      await runningGroup.waitFor();
      push({ ...chat, items: [handoff, { id: 'session:12:0', kind: 'note', text: 'After stale foreground update' }] });
      await page.getByText('After stale foreground update').waitFor();
      assert.ok(await runningGroup.isVisible());
      push({ ...chat, items: [{
        ...handoff, calls: [{ id: handoffCall.id, tool: 'Bash', summary: 'Exit status unavailable', ok: false, background: true }],
      }] });
      await handoffGroup.getByRole('button', { name: /^Exit status unavailable/ }).waitFor();

      interaction = { state: 'idle', kind: 'background', background: 'Fixture task running', seen: 'task', actions: [{ key: 'stop', label: 'Stop task' }] };
      await panel.getByText('Fixture task running').waitFor();
      await button('Stop task').click();
      await panel.getByText('Done', { exact: true }).waitFor();
      assert.deepEqual(actions.at(-1), { seen: 'task', action: 'stop' });
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth));

      await page.getByRole('button', { name: 'Terminal', exact: true }).click();
      await panel.waitFor({ state: 'detached' });
      const terminalPolls = polls;
      await page.waitForTimeout(1200);
      assert.equal(polls, terminalPolls);
      await page.getByRole('button', { name: 'Rich Text' }).click();
      await panel.getByText('Done', { exact: true }).waitFor();
      assert.ok(polls > terminalPolls);
    } else {
      assert.equal(polls, 0);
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
