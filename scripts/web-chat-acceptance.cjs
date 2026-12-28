// Optional browser fixture for the checked-in web bundle. Requires Chrome
// and playwright-core (>= 1.48) on NODE_PATH. No running daemon or credentials.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require('playwright-core');
const dist = process.env.LASAGNA_WEB_DIST || path.resolve(__dirname, '../internal/web/dist');

async function check(browser, agent, width) {
  const page = await browser.newPage({ viewport: { width, height: 760 }, hasTouch: width <= 699, isMobile: width <= 699 });
  page.setDefaultTimeout(4000);
  page.on('pageerror', error => console.error(error));

  try {
    const work = {
      id: 'fixture', summary: 'Screenshot fixture', agent, native_chat: agent !== 'claude',
      status: 'running', agent_session_id: agent === 'codex' ? '' : 'session', folder: '/fixture/Example work', repos: [], attachments: [],
    };
    const otherWork = { id: 'other', summary: 'Another work', agent: 'claude', status: 'running' };
    const uploads = [];
    const actions = [];
    const sends = [];
    const queue = new Map();
    const requests = [];
    let queueSequence = 0;
    let rejectSend = false;
    let delaySend;
    let delayUpload;
    let failInteractionRead = false;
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
    const screenshot = { id: 'fixture-screenshot', name: 'Screenshot.png', content_type: 'image/png', size: 68 };
    const report = { id: 'fixture-report', revision: 2, name: 'Report.pdf', content_type: 'application/pdf', size: 1200 };
    const vector = { id: 'fixture-vector', name: 'Untrusted.svg', content_type: 'image/svg+xml', size: 42 };
    const pngBytes = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Wl2WUkAAAAASUVORK5CYII=', 'base64');
    await page.route('**/*', async route => {
      const { pathname, searchParams } = new URL(route.request().url());
      requests.push([route.request().method(), pathname]);
      if (pathname === '/' || pathname.startsWith('/app/')) {
        return route.fulfill({ path: path.join(dist, pathname === '/' ? 'index.html' : path.basename(pathname)) });
      }
      if (pathname === '/works/fixture/attachments') {
        assert.equal(searchParams.get('draft'), '1');
        const name = searchParams.get('name');
        uploads.push(name);
        if (delayUpload) await delayUpload;
        if (fail) return route.fulfill({ status: 413, body: 'Fixture attachment failed' });
        const n = work.attachments.length + 1;
        const attached = { n, name, path: 'attachments/' + n + '-' + name.replaceAll(' ', '-'), size: route.request().postDataBuffer().length };
        work.attachments.push(attached);
        return route.fulfill({ json: attached });
      }
      if (pathname.startsWith('/works/fixture/attachments/')) {
        const attached = work.attachments.find(item => String(item.n) === pathname.split('/').pop());
        if (!attached) return route.fulfill({ status: 404 });
        if (attached.name.endsWith('.pdf')) return route.fulfill({ body: '%PDF-1.7', contentType: 'application/octet-stream' });
        return route.fulfill({ body: pngBytes, contentType: 'image/png' });
      }
      if (pathname === '/works/fixture/send') {
        const send = route.request().postDataJSON();
        sends.push(send);
        if (delaySend) await delaySend;
        if (rejectSend) return route.fulfill({ status: 409, body: 'The agent is reconnecting. Try again in a moment.' });
        if (!work.native_chat) {
          push({ type: 'chat', id: work.id, items: [{ id: 'claude:' + sends.length, kind: 'user', text: send.text }] });
          return route.fulfill({ status: 204 });
        }
        if (send.text === '/status') interaction = { state: 'idle', kind: 'command', title: '/status', body: 'Context 42%\nModel fixture', status: 'Plan mode' };
        else if (send.text === '/model') interaction = picker;
        else if (send.text === 'Confirm delivery' || send.text === 'This draft should survive a failed send') return route.fulfill({ status: 204 });
        else {
          const sequence = ++queueSequence;
          const queued = work.offline ? 'held-' + sequence.toString(16).padStart(32, '0') : 'q' + sequence;
          queue.set(queued, { id: queued, text: send.text, session: send.agent_session_id, state: 'queued', offline: !!work.offline });
          if (send.text.startsWith('Recover this failed queued message')) {
            queue.set(queued, { ...queue.get(queued), state: 'failed', error: 'The pane changed. This message was not sent.' });
          }
          return route.fulfill({ status: 202, json: { queued } });
        }
        return route.fulfill({ json: { terminal: true } });
      }
      if (pathname === '/works/fixture/outbox') {
        return route.fulfill({ json: { outbox: [...queue.values()].filter(item => item.offline && item.state === 'queued') } });
      }
      if (pathname.startsWith('/works/fixture/outbox/')) {
        const queued = pathname.split('/').pop();
        const entry = queue.get(queued);
        if (!entry) return route.fulfill({ status: 404 });
        if (route.request().method() === 'DELETE' && entry.state === 'queued') entry.state = 'cancelled';
        return route.fulfill({ json: { state: entry.state, error: entry.error } });
      }
      if (pathname === '/works/fixture/artifacts/' + screenshot.id) {
        return route.fulfill({ body: pngBytes, contentType: 'image/png' });
      }
      if (pathname === '/works/fixture/artifacts/' + report.id + '/versions/2') {
        return route.fulfill({ body: '%PDF fixture', contentType: 'application/pdf',
          headers: { 'Content-Disposition': 'attachment; filename="Report.pdf"' } });
      }
      if (pathname === '/works/fixture/interaction') {
        if (route.request().method() === 'GET') {
          polls++;
          if (failInteractionRead) return route.fulfill({ status: 503, body: 'Agent state unavailable' });
          return route.fulfill({ json: interaction });
        }
        const response = route.request().postDataJSON();
        actions.push(response);
        if (response.seen === 'expired') {
          interaction = question;
          return route.fulfill({ status: 409, body: 'Expired' });
        }
        if (response.seen === 'expired-stop') {
          interaction = { state: 'idle' };
          return route.fulfill({ status: 409, body: 'Expired stop action' });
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
          case 'interrupt':
            interaction = { state: 'done', status: 'Response stopped' };
            break;
          default: throw new Error('Unexpected action ' + response.action);
        }
        return route.fulfill({ json: interaction });
      }
      const responses = {
        '/web/me': {}, '/works/fixture/chat': { items: [] }, '/teammates': { teammates: [] },
        '/works/fixture/commands': [
          { name: 'status', description: 'Show context and model', source: 'built-in' },
          { name: 'model', description: 'Choose a model', source: 'built-in' },
          { name: 'fixture-skill', description: 'Use the fixture skill', source: 'skill', insert_text: '$fixture-skill' },
        ],
        '/workflows': { on: 120, workflows: [] },
      };
      return route.fulfill({ json: responses[pathname] ?? [] });
    });
    await page.routeWebSocket('**/*', ws => {
      if (new URL(ws.url()).pathname !== '/events') return;
      push = event => ws.send(JSON.stringify(event));
      push({ type: 'snapshot', works: [work, otherWork] });
    });

    await page.goto('http://lasagna.test/#work=fixture');
    const composer = page.locator('#composer');
    const attachment = page.getByLabel('Attach an image or PDF', { exact: true });
    const panel = page.getByRole('region', { name: 'Agent interaction' });
    const button = name => panel.getByRole('button', { name, exact: true });
    if (agent === 'codex') {
      await button('Continue setup').waitFor();
      assert.ok(await composer.isDisabled());
      await button('Continue setup').click();
      assert.deepEqual(actions.at(-1), { seen: 'setup', action: 'continue' });
    }
    await composer.fill('Retain this draft');
    assert.equal(await attachment.getAttribute('accept'), 'image/png,image/jpeg,image/gif,image/webp,application/pdf');

    await attachment.setInputFiles({ name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('notes') });
    await page.getByText('Attach a PNG, JPEG, GIF, WebP or PDF file.', { exact: true }).waitFor();
    assert.deepEqual(uploads, []);

    const png = { name: 'test image.png', mimeType: 'image/png', buffer: pngBytes };
    await attachment.setInputFiles(png);
    await page.getByText('Fixture attachment failed', { exact: true }).waitFor();
    assert.equal(await composer.inputValue(), 'Retain this draft');

    fail = false;
    const draftPreviews = page.locator('.draft-attachments');
    const chatView = page.getByRole('region', { name: 'Conversation' });
    const waitForImage = async (within, name) => {
      const image = within.getByRole('img', { name, exact: true });
      await image.waitFor();
      await image.scrollIntoViewIfNeeded();
      assert.ok(await image.evaluate(async img => {
        await img.decode();
        return img.naturalWidth > 0;
      }));
      return image;
    };
    await page.getByRole('button', { name: 'Retry attachment' }).click();
    const firstImage = await waitForImage(draftPreviews, png.name);
    assert.equal(await firstImage.getAttribute('src'), '/works/fixture/attachments/1');
    assert.equal(await composer.inputValue(), 'Retain this draft');
    assert.deepEqual(uploads, ['test image.png', 'test image.png']);
    const second = { ...png, name: 'another image.png' };
    let releaseUpload;
    delayUpload = new Promise(resolve => { releaseUpload = resolve; });
    try {
      await attachment.setInputFiles([second, { name: 'spec.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.7') }]);
      await page.getByText('Attaching…', { exact: true }).waitFor();
      await composer.fill('An edited draft');
    } finally {
      releaseUpload();
      delayUpload = undefined;
    }
    await waitForImage(draftPreviews, second.name);
    await draftPreviews.getByRole('link', { name: 'spec.pdf', exact: true }).waitFor();
    assert.equal(uploads.at(-1), 'spec.pdf');
    assert.equal(await composer.inputValue(), 'An edited draft');
    // Navigate back on the first frame of the other work, before a delayed
    // URL update can overwrite the new hash. Check isolation in that frame.
    await page.evaluate(() => {
      const switched = new MutationObserver(() => {
        if (document.querySelector('#composer')?.value !== '') return;
        switched.disconnect();
        requestAnimationFrame(() => {
          window.draftWasHidden = !document.querySelector('.draft-attachments');
          location.hash = 'work=fixture';
        });
      });
      switched.observe(document.body, { childList: true, subtree: true });
      location.hash = 'work=other';
    });
    await page.waitForFunction(() => window.draftWasHidden !== undefined);
    assert.equal(await page.evaluate(() => window.draftWasHidden), true);
    await waitForImage(draftPreviews, png.name);
    assert.equal(await composer.inputValue(), 'An edited draft');
    await page.reload();
    await waitForImage(draftPreviews, second.name);
    assert.equal(await composer.inputValue(), 'An edited draft');
    await draftPreviews.getByRole('button', { name: 'Remove ' + png.name, exact: true }).click();
    await firstImage.waitFor({ state: 'detached' });
    assert.equal(await composer.inputValue(), 'An edited draft');
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth));

    const chat = { type: 'chat', id: work.id };
    const sendButton = page.getByRole('button', { name: 'Send', exact: true });
    const sentBubble = chatView.locator('.bubble-row').filter({ hasText: 'An edited draft' });
    let releaseSend;
    if (work.native_chat) delaySend = new Promise(resolve => { releaseSend = resolve; });
    await sendButton.click();
    if (work.native_chat) {
      try {
        await sentBubble.getByText('Sending…', { exact: true }).waitFor();
        await waitForImage(sentBubble, second.name);
      } finally {
        releaseSend();
        delaySend = undefined;
      }
      await sentBubble.getByText('Queued', { exact: true }).waitFor();
      queue.get('q' + queueSequence).state = 'sent';
      await sentBubble.getByText('Sent', { exact: true }).waitFor();
      push({ ...chat, items: [{ id: 'session:0:0', kind: 'user', text: sends.at(-1).text }] });
      await sentBubble.getByText('Delivered', { exact: true }).waitFor();
    }
    await waitForImage(sentBubble, second.name);
    await sentBubble.getByRole('link', { name: 'spec.pdf', exact: true }).waitFor();
    assert.equal(await sentBubble.locator('.bubble').textContent(), 'An edited draft');
    const expected = 'An edited draft `/fixture/Example work/attachments/2-another-image.png` `/fixture/Example work/attachments/3-spec.pdf`';
    assert.equal(sends.at(-1).text, expected);
    assert.equal(await sentBubble.getByRole('img', { name: png.name, exact: true }).count(), 0);
    await draftPreviews.waitFor({ state: 'detached' });

    await composer.evaluate(el => {
      const files = new DataTransfer();
      files.items.add(new File([new Uint8Array([137, 80, 78, 71])], 'image.png', { type: 'image/png' }));
      el.dispatchEvent(new ClipboardEvent('paste', { bubbles: true, cancelable: true, clipboardData: files }));
    });
    await waitForImage(draftPreviews, 'pasted-1.png');
    assert.equal(uploads.at(-1), 'pasted-1.png');
    assert.equal(await composer.inputValue(), '');
    rejectSend = true;
    await sendButton.click();
    await page.getByText('The agent is reconnecting.', { exact: false }).waitFor();
    await waitForImage(draftPreviews, 'pasted-1.png');
    rejectSend = false;
    await sendButton.click();
    const pasted = chatView.locator('.bubble-row').filter({ has: page.getByRole('img', { name: 'pasted-1.png', exact: true }) });
    if (work.native_chat) {
      await pasted.getByText('Queued', { exact: true }).waitFor();
      queue.get('q' + queueSequence).state = 'sent';
      await pasted.getByText('Sent', { exact: true }).waitFor();
      push({ ...chat, items: [{ id: 'session:0:1', kind: 'user', text: sends.at(-1).text }] });
      await pasted.getByText('Delivered', { exact: true }).waitFor();
    }
    await waitForImage(pasted, 'pasted-1.png');
    assert.equal(sends.at(-1).text, '`/fixture/Example work/attachments/4-pasted-1.png`');
    assert.equal(await pasted.locator('.bubble').count(), 0);
    const unsafe = 'https://example.test/attachments/1-test-image.png /tmp/attachments/1-test-image.png attachments/999-unknown.png';
    push({ ...chat, items: [{ id: 'session:0:2', kind: 'user', text: unsafe },
      { id: 'session:0:3', kind: 'user', text: 'Old reference /fixture/Example work/attachments/1-test-image.png' }] });
    await chatView.getByText(unsafe, { exact: true }).waitFor();
    const oldBubble = chatView.locator('.bubble-row').filter({ hasText: 'Old reference' });
    await waitForImage(oldBubble, png.name);
    assert.equal(await oldBubble.locator('.bubble').textContent(), 'Old reference');
    assert.ok(requests.every(([, url]) => !url.endsWith('/attachments/999')));

    sends.length = 0;
    await composer.fill('Retain this draft');
    if (work.native_chat) {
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
      await composer.fill('');
      await page.getByRole('button', { name: 'Browse commands' }).click();
      await page.getByRole('listbox', { name: 'Commands' }).waitFor();
      assert.ok(await composer.getAttribute('aria-activedescendant'));
      await composer.press('Enter');
      assert.equal(await composer.inputValue(), '$fixture-skill ');
      assert.equal(sends.length, 0);
      await composer.fill('Add an argument');
      await page.getByRole('button', { name: 'Browse commands' }).click();
      await page.getByRole('option', { name: /\$fixture-skill/ }).click();
      assert.equal(await composer.inputValue(), '$fixture-skill Add an argument');
      await send('/skills');
      const skillList = page.getByRole('listbox', { name: 'Skills' });
      await skillList.waitFor();
      await composer.fill('/skills missing');
      await page.getByText('No matching skills', { exact: true }).waitFor();
      assert.ok(await page.getByRole('button', { name: 'Send', exact: true }).isDisabled());
      await composer.fill('/skills fixture');
      await skillList.getByRole('option', { name: /\$fixture-skill/ }).click();
      assert.equal(await composer.inputValue(), '$fixture-skill ');
      assert.equal(sends.length, 0);
      rejectSend = true;
      await send('This draft should survive a failed send');
      await page.getByText('The agent is reconnecting.', { exact: false }).waitFor();
      assert.equal(await composer.inputValue(), 'This draft should survive a failed send');
      rejectSend = false;
      await page.getByRole('button', { name: 'Send', exact: true }).click();
      await page.waitForFunction(() => document.querySelector('#composer').value === '');
      await send('Confirm delivery');
      await page.getByText('Confirm delivery', { exact: true }).waitFor();
      const delivered = page.locator('.bubble-row').filter({ hasText: 'Confirm delivery' });
      await delivered.getByText('Sent', { exact: true }).waitFor();
      push({ ...chat, items: [{ id: 'session:3:0', kind: 'user', text: 'Confirm delivery' }] });
      await delivered.getByText('Delivered', { exact: true }).waitFor();
      assert.equal(await delivered.count(), 1);
      push({ ...chat, native_reset, items: [{ id: 'session:3:0', kind: 'user', text: 'Replacement transcript message' }] });
      await page.getByText('Replacement transcript message', { exact: true }).waitFor();
      assert.equal(await page.getByText('Delivered', { exact: true }).count(), 0);
      const retryImage = { ...png, name: 'retry.png' };
      await attachment.setInputFiles(retryImage);
      await waitForImage(draftPreviews, retryImage.name);
      await send('Recover this failed queued message');
      const failedSend = page.locator('.bubble-row').filter({ hasText: 'Recover this failed queued message' });
      await failedSend.getByText('The pane changed. This message was not sent.').waitFor();
      await waitForImage(failedSend, retryImage.name);
      await composer.fill('Keep this draft');
      await failedSend.getByRole('button', { name: 'Restore draft' }).click();
      assert.equal(await composer.inputValue(), 'Keep this draft\n\nRecover this failed queued message');
      await waitForImage(draftPreviews, retryImage.name);
      await draftPreviews.getByRole('button', { name: 'Remove ' + retryImage.name }).click();
      await send('/status');
      assert.equal(sends.at(-1)?.text, '/status');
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

      interaction = { state: 'working', guard_status: 'unverified', seen: 'active-turn', actions: [{ key: 'interrupt', label: 'Stop' }] };
      await panel.getByText('Thinking', { exact: true }).waitFor();
      await panel.getByText('Repository hook not yet verified', { exact: true }).click();
      await panel.getByText('Some hook changes take effect on the next launch.', { exact: false }).waitFor();
      await panel.getByText('Repository hook not yet verified', { exact: true }).click();
      await composer.fill('Keep this unsent draft');
      page.once('dialog', async dialog => { assert.equal(dialog.type(), 'confirm'); await dialog.dismiss(); });
      await button('Stop').click();
      assert.ok(!actions.some(action => action.action === 'interrupt'));
      await page.getByRole('button', { name: 'Browse commands' }).click();
      await composer.press('Escape');
      await page.getByRole('listbox', { name: 'Commands' }).waitFor({ state: 'detached' });
      assert.ok(!actions.some(action => action.action === 'interrupt'));
      page.once('dialog', async dialog => { assert.equal(dialog.message(), 'Stop the current response?'); await dialog.accept(); });
      await composer.press('Escape');
      await panel.getByText('Response stopped', { exact: true }).waitFor();
      assert.deepEqual(actions.at(-1), { seen: 'active-turn', action: 'interrupt' });
      assert.equal(await composer.inputValue(), 'Keep this unsent draft');

      interaction = { state: 'working', guard_status: 'observed', seen: 'expired-stop', actions: [{ key: 'interrupt', label: 'Stop' }] };
      await panel.getByText('Repository hook seen', { exact: true }).waitFor();
      page.once('dialog', async dialog => dialog.accept());
      await button('Stop').click();
      await panel.getByRole('alert').getByText('The agent state changed.', { exact: false }).waitFor();
      failInteractionRead = true;
      await panel.getByText('Agent state unavailable', { exact: true }).waitFor();
      failInteractionRead = false;
      interaction = { state: 'working' };
      await button('Retry connection').click();
      const calls = [{
        tool: 'Bash', summary: 'fixture command', running: true, ok: false, at: new Date().toISOString(),
        detail: '<img src=x onerror=alert(1)>\nPreview at http://127.0.0.1:5173/ui.', links: ['https://example.test/artifact', 'javascript:alert(1)', '/private'],
        artifacts: [report],
      }];
      const tool = { id: 'session:9:0', kind: 'tools', calls };
      push({ ...chat, items: [tool] });
      await panel.getByText('Running tools', { exact: true }).waitFor();
      await page.getByLabel('Bash details').click();
      assert.match(await page.locator('.call-detail-text').textContent(), /<img src=x/);
      assert.equal(await page.locator('.call-detail-text img').count(), 0);
      assert.equal(await page.getByRole('link', { name: 'http://127.0.0.1:5173/ui' }).getAttribute('href'), 'http://127.0.0.1:5173/ui');
      const file = page.getByRole('link', { name: 'Download Report.pdf' });
      assert.equal(await file.getAttribute('download'), 'Report.pdf');
      assert.equal(await file.getAttribute('href'), '/works/fixture/artifacts/fixture-report/versions/2');
      const downloading = page.waitForEvent('download');
      await file.click();
      assert.equal((await downloading).suggestedFilename(), 'Report.pdf');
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

      const child = { id: 'session:13:0', kind: 'tools', calls: [{
        id: 'child:fixture', tool: 'Agent', summary: 'Review fixture', ok: false, running: true,
        agent: { type: 'reviewer', description: 'Review fixture', running: true },
      }] };
      push({ ...chat, items: [child] });
      const childGroup = page.locator('.tools').filter({ has: page.getByRole('button', { name: /Running subagent reviewer|Ran 1 subagent/ }) });
      await childGroup.getByRole('button', { name: /Running subagent reviewer/ }).waitFor();
      push({ ...chat, items: [{ ...child, calls: [{ ...child.calls[0], running: false,
        agent: { type: 'reviewer', description: 'Interrupted' },
      }] }] });
      await childGroup.getByRole('button', { name: /Ran 1 subagent/ }).click();
      await childGroup.getByRole('button', { name: /reviewer.*Interrupted/ }).waitFor();

      push({ ...chat, items: [{ id: 'session:14:0', kind: 'assistant',
        markdown: 'Preview at `localhost:3000/demo` or https://localhost:4000/demo. [Alternate address](http://127.0.0.23:9000/). Ignore http://localhost.invalid:80.',
        artifacts: [screenshot, vector,
          { id: 'demo', title: 'City guide', url: 'https://example.org/demo' },
          { id: 'local', title: 'Local demo', url: 'http://localhost:8123/' },
          { id: 'bad', title: 'Invalid demo', url: 'javascript:alert(1)' }],
      }] });
      await page.getByRole('link', { name: 'localhost:3000/demo', exact: true }).waitFor();
      await page.getByRole('link', { name: 'https://localhost:4000/demo', exact: true }).waitFor();
      await page.getByRole('link', { name: 'Alternate address', exact: true }).waitFor();
      assert.equal(await page.getByRole('link', { name: /localhost\.invalid/ }).count(), 0);
      const shared = page.getByRole('link', { name: 'City guide', exact: true });
      assert.equal(await shared.getAttribute('href'), 'https://example.org/demo');
      assert.equal(await shared.getAttribute('download'), null);
      assert.equal(await page.locator('.chat-artifacts a[href*="8123"], .chat-artifacts a[href^="javascript:"]').count(), 0);
      await page.getByText('Open in Lasagna on Mac', { exact: true }).waitFor();
      const image = page.getByRole('img', { name: 'Screenshot.png' });
      await image.scrollIntoViewIfNeeded();
      await image.evaluate(el => el.decode());
      assert.equal(await page.getByRole('img', { name: 'Untrusted.svg' }).count(), 0);
      const svg = page.getByRole('link', { name: 'Download Untrusted.svg' });
      assert.equal(await svg.getAttribute('download'), 'Untrusted.svg');
      assert.ok(!requests.some(([, url]) => url.endsWith(vector.id)));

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

      const offlineImage = { ...png, name: 'offline.png' };
      await attachment.setInputFiles(offlineImage);
      await waitForImage(draftPreviews, offlineImage.name);
      Object.assign(work, { node: 'Fixture machine', offline: true, offline_queue_key: 'fixture-launch' });
      push({ type: 'updated', work });
      await page.getByText('Fixture machine is offline', { exact: true }).waitFor();
      await panel.waitFor({ state: 'detached' });
      assert.equal(await page.getByRole('link', { name: 'localhost:3000/demo', exact: true }).count(), 0);
      assert.equal(await page.getByRole('link', { name: 'Alternate address', exact: true }).count(), 0);
      await page.getByText('Alternate address', { exact: true }).waitFor();
      assert.equal(await page.getByText('Alternate address', { exact: true }).getAttribute('title'), 'Open this address on the machine running the work.');
      const offlineStarts = requests.length;
      assert.ok(await attachment.isDisabled());
      await composer.fill('/model');
      const queueMessage = page.getByRole('button', { name: 'Queue message', exact: true });
      assert.ok(await queueMessage.isDisabled());
      await composer.fill('$fixture-skill');
      assert.ok(await queueMessage.isDisabled());
      await composer.fill('Keep this for the offline machine');
      await queueMessage.click();
      const offlineBubble = page.locator('.bubble-row').filter({ hasText: 'Keep this for the offline machine' });
      await offlineBubble.getByText('Queued', { exact: true }).waitFor();
      assert.equal(sends.at(-1).queue_if_busy, true);
      assert.equal(sends.at(-1).text, 'Keep this for the offline machine ' + work.attachments.at(-1).path);
      await page.reload();
      await page.getByText('Fixture machine is offline', { exact: true }).waitFor();
      await offlineBubble.getByText('Queued', { exact: true }).waitFor();
      await offlineBubble.getByText(offlineImage.name, { exact: true }).waitFor();
      await offlineBubble.getByRole('button', { name: 'Cancel queued message' }).click();
      await offlineBubble.waitFor({ state: 'detached' });
      assert.ok(requests.slice(offlineStarts).every(([, url]) => !/\/works\/fixture\/(chat|interaction|screen|commands|models|attachments|servers)(?:\/|$)/.test(url)));
      work.offline = false;
      push({ type: 'updated', work });
      await panel.getByText('Done', { exact: true }).waitFor();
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
    for (const [agent, width] of [['claude', 1280], ['codex', 1280], ['muse', 1280], ['claude', 320], ['codex', 320], ['muse', 320]]) {
      await check(browser, agent, width);
    }
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
