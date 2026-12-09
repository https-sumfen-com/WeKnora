// User-authorized independent HEADLESS browser. No existing Chrome profile,
// remote-debugging session, native window, mouse, production URL or token used.
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const {chromium} = require('playwright');

(async () => {
  const [credentials, output, mode] = process.argv.slice(2);
  assert.ok(mode === undefined || mode === 'install-source');
  const info = JSON.parse(fs.readFileSync(credentials, 'utf8'));
  if (info.format !== 1 || info.base_url !== 'http://127.0.0.1:28180' || info.email !== 'personal-a-20261209@example.invalid') {
    throw new Error('Only the named loopback acceptance fixture is allowed');
  }
  fs.mkdirSync(output, {recursive: true});
  const browser = await chromium.launch({headless: true, chromiumSandbox: true,
    executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe'});
  const context = await browser.newContext({viewport: {width: 1440, height: 1000}, acceptDownloads: true});
  const page = await context.newPage();
  page.setDefaultNavigationTimeout(120000);
  page.setDefaultTimeout(60000);
  const failures = [];
  const networkFailures = [];
  page.on('pageerror', error => { failures.push(error.message); console.error('BROWSER_PAGE_ERROR ' + error.message); });
  page.on('console', message => { if (message.type() === 'error') console.error('BROWSER_CONSOLE_ERROR ' + message.text().replaceAll(info.password, '[redacted]')); });
  page.on('requestfailed', request => networkFailures.push(new URL(request.url()).pathname + ': ' + request.failure()?.errorText));
  await context.route('**/*', route => {
    const url = route.request().url();
    if (url.startsWith(info.base_url + '/') || url.startsWith('data:') || url.startsWith('blob:')) return route.continue();
    return route.abort();
  });
  try {
    // /login deliberately renders the SSO-only entry notice in this fork.
    // The repository's existing /login-back is the normal password form;
    // only our own fixture credentials are used, no auth state is bypassed.
    await page.goto(info.base_url + '/login-back', {waitUntil: 'domcontentloaded', timeout: 120000});
    console.log('HEADLESS_DOCUMENT_LOADED ' + page.url());
    console.log('HEADLESS_INITIAL_VISIBLE ' + (await page.locator('body').innerText()).slice(0, 6000));
    await page.locator('input[type="password"]').waitFor({state: 'visible', timeout: 120000});
    console.log('HEADLESS_INITIAL_PAGE\n' + (await page.locator('body').innerText()).slice(0, 10000));
    await page.screenshot({path: path.join(output, 'initial.png'), fullPage: true});
    await page.locator('input[autocomplete="email"]').fill(info.email);
    await page.locator('input[type="password"]').fill(info.password);
    const loginResponse = page.waitForResponse(response => response.url().endsWith('/api/v1/auth/login') && response.request().method() === 'POST');
    await page.locator('button[type="submit"]').click();
    if ((await loginResponse).status() !== 200) throw new Error('Fixture browser login failed');
    await page.waitForURL(url => !url.pathname.startsWith('/login'), {timeout: 60000});
    console.log('HEADLESS_AUTHENTICATED_PAGE\n' + (await page.locator('body').innerText()).slice(0, 12000));
    await page.screenshot({path: path.join(output, 'authenticated.png'), fullPage: true});
    await page.getByText('工具箱', {exact: true}).click();
    await page.locator('.toolbox-installed-btn').waitFor({state: 'visible', timeout: 60000});
    if (mode === 'install-source') {
      // Keyboard-activate the REAL personal action for a newly published ZIP.
      // No API shortcut/token injection or old "install to sandbox" endpoint.
      const card = page.locator('.market-card').filter({has: page.getByRole('heading', {name: '验收源码依赖', exact: true})}).first();
      await card.waitFor({state: 'visible'});
      const action = card.getByRole('button', {name: '安装到我的账户', exact: true});
      await action.focus();
      const accepted = page.waitForResponse(response => response.url().endsWith('/api/v1/marketplace/personal/skill/acceptance-source') && response.request().method() === 'POST');
      await action.press('Enter');
      const response = await accepted;
      assert.equal(response.status(), 202, 'new complete ZIP installation must be accepted, not 403');
      const result = await response.json();
      assert.ok(result.task?.id && !result.data?.active_version_id);
      assert.notEqual(result.task.status, 'ready', '202 must not be presented as already usable');
      await page.locator('.toolbox-installed-btn').click();
      const row = page.locator('.personal-installs__row').filter({has: page.getByRole('heading', {name: '验收源码依赖', exact: true})});
      await row.waitFor({state: 'visible'});
      const initial = (await row.getByRole('status').innerText()).trim();
      assert.notEqual(initial, '可使用');
      await page.screenshot({path: path.join(output, 'source-install-progress.png'), fullPage: true});
      console.log('headless_keyboard_personal_zip_install_http_202_progress_not_false_ready_passed');
      await page.waitForFunction(() => {
        const row = [...document.querySelectorAll('.personal-installs__row')].find(el => el.querySelector('h3,h4')?.textContent === '验收源码依赖');
        const status = row?.querySelector('[role="status"]')?.textContent || '';
        if (/失败|已取消/.test(status)) throw new Error('Source dependency installation failed; inspect private canary task');
        return status.trim() === '可使用';
      }, undefined, {timeout: 16 * 60 * 1000, polling: 1000});
      await row.getByRole('button', {name: '预览', exact: true}).click();
      await page.getByRole('button', {name: 'references/input.js', exact: true}).click();
      await page.waitForFunction(() => document.querySelector('.personal-file-preview')?.textContent.includes('var answer = 40 + 2;'));
      await page.screenshot({path: path.join(output, 'source-install-ready-private-reference.png'), fullPage: true});
      await page.setViewportSize({width: 390, height: 844});
      await page.waitForFunction(() => {
        const box = document.querySelector('.personal-file-preview')?.getBoundingClientRect();
        return box && box.left >= -1 && box.right <= innerWidth + 1;
      });
      await page.screenshot({path: path.join(output, 'source-private-preview-narrow.png'), fullPage: true});
      await page.keyboard.press('Escape');
      await page.locator('.personal-file-preview').waitFor({state: 'hidden'});
      await page.setViewportSize({width: 1440, height: 1000});
      console.log('headless_narrow_private_preview_and_keyboard_close_passed');
      console.log('headless_personal_source_dependency_zip_ready_and_private_reference_preview_passed');
    } else {
      await page.locator('.toolbox-installed-btn').click();
    }
    const pythonRow = page.locator('.personal-installs__row').filter({has: page.getByRole('heading', {name: '验收成本分析', exact: true})});
    await pythonRow.waitFor({state: 'visible', timeout: 60000});
    assert.equal((await pythonRow.getByRole('status').innerText()).trim(), '可使用');
    await pythonRow.getByRole('button', {name: '预览', exact: true}).click();
    await page.getByRole('button', {name: 'references/input.csv', exact: true}).click();
    await page.locator('.personal-file-preview').waitFor({state: 'visible'});
    await page.waitForFunction(() => document.querySelector('.personal-file-preview')?.textContent.includes('seeds,75'));
    assert.equal((await page.locator('.personal-file-preview').innerText()).trim(), 'item,cost\nseeds,75\nlabor,50');
    await page.screenshot({path: path.join(output, 'python-private-preview.png'), fullPage: true});
    console.log('headless_authenticated_personal_install_list_and_private_reference_preview_passed');
    await page.keyboard.press('Escape');
    await page.locator('.personal-file-preview').waitFor({state: 'hidden'});
    await page.getByText('产物', {exact: true}).click();
    await page.getByText('cost-summary.csv', {exact: true}).first().waitFor({state: 'visible', timeout: 60000});
    console.log('HEADLESS_ARTIFACT_PAGE\n' + (await page.locator('body').innerText()).slice(0, 12000));
    await page.screenshot({path: path.join(output, 'artifact-library.png'), fullPage: true});
    const artifactRow = page.locator('.artifact-row').filter({has: page.getByText('cost-summary.csv', {exact: true})}).first();
    const downloaded = page.waitForEvent('download');
    await artifactRow.getByRole('button', {name: /下载/}).click();
    const file = await downloaded;
    assert.equal(file.suggestedFilename(), 'cost-summary.csv');
    const target = path.join(output, 'cost-summary.csv');
    await file.saveAs(target);
    const body = fs.readFileSync(target);
    assert.equal(body.toString('utf8'), 'total\n125\n');
    assert.equal(crypto.createHash('sha256').update(body).digest('hex'), info.downloads['acceptance-python'].sha256);
    console.log('headless_browser_ui_authenticated_artifact_download_content_and_hash_passed');
    if (info.downloads['acceptance-source']) {
      const row = page.locator('.artifact-row').filter({has: page.getByText('source-result.js', {exact: true})}).first();
      const downloadedSource = page.waitForEvent('download');
      await row.getByRole('button', {name: /下载/}).click();
      const sourceFile = await downloadedSource;
      assert.equal(sourceFile.suggestedFilename(), 'source-result.js');
      const filePath = path.join(output, 'source-result.js');
      await sourceFile.saveAs(filePath);
      const sourceBody = fs.readFileSync(filePath);
      assert.equal(sourceBody.toString('utf8'), 'var answer=40+2;\n');
      assert.equal(crypto.createHash('sha256').update(sourceBody).digest('hex'), info.downloads['acceptance-source'].sha256);
      console.log('headless_python_source_dependency_runtime_artifact_download_verified');
    }
    await artifactRow.locator('.session-link').click();
    // The hidden platform-assistant aside owns another editor; target only
    // the visible conversation editor, never the user's separate UI window.
    const editor = page.locator('textarea[name="description"]:visible');
    await editor.waitFor({state: 'visible', timeout: 60000});
    await editor.pressSequentially('@acceptance', {delay: 35});
    await page.locator('.mention-list').waitFor({state: 'visible', timeout: 30000});
    await page.locator('.mention-list').getByText(/acceptance-python|验收成本分析/).first().waitFor({state: 'visible', timeout: 30000});
    console.log('HEADLESS_MENTION_PAGE\n' + (await page.locator('body').innerText()).slice(0, 12000));
    await page.screenshot({path: path.join(output, 'chat-skill-mention.png'), fullPage: true});
    console.log('headless_browser_session_skill_mention_picker_passed');
    console.log('headless_isolated_browser_started_without_mouse_or_existing_profile');
    if (failures.length) throw new Error('Browser errors: ' + failures.join('; '));
  } catch (error) {
    await page.screenshot({path: path.join(output, 'failure.png'), fullPage: true}).catch(() => {});
    console.error(String(error).replaceAll(info.password, '[fixture password redacted]'));
    console.error('Page errors: ' + JSON.stringify(failures));
    console.error('Network failures: ' + JSON.stringify(networkFailures));
    console.error('Visible page: ' + (await page.locator('body').innerText().catch(() => '')).slice(0, 6000));
    process.exitCode = 1;
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error.message); process.exitCode = 1; });
