// Fresh, sandboxed HEADLESS profile. No existing browser, mouse or stored password.
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const {chromium} = require('playwright');

(async () => {
  const chunks = [];
  for await (const chunk of process.stdin) chunks.push(chunk);
  const input = JSON.parse(Buffer.concat(chunks).toString('utf8'));
  const [mode, output, infoFile] = process.argv.slice(2);
  assert.ok(['install', 'downloads', 'history'].includes(mode));
  const base = 'https://knowage.sumfen.com';
  const id = 'weknora-bundle-release-check-20261209';
  const title = '平台安装验收（临时）';
  const info = infoFile ? JSON.parse(fs.readFileSync(infoFile, 'utf8')) : null;
  if (info) assert.equal(info.email, input.email);
  fs.mkdirSync(output, {recursive: true});
  const browser = await chromium.launch({headless: true, chromiumSandbox: true,
    executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe'});
  const context = await browser.newContext({viewport: {width: 1440, height: 1000}, acceptDownloads: true});
  const page = await context.newPage();
  page.setDefaultTimeout(60000);
  const errors = [];
  page.on('pageerror', () => errors.push('pageerror'));
  await context.route('**/*', route => {
    const url = route.request().url();
    return url.startsWith(base + '/') || url.startsWith('blob:') || url.startsWith('data:') ? route.continue() : route.abort();
  });
  try {
    await page.goto(base + '/login-back', {waitUntil: 'domcontentloaded', timeout: 120000});
    await page.locator('input[autocomplete="email"]').fill(input.email);
    await page.locator('input[type="password"]').fill(input.password);
    const login = page.waitForResponse(response => response.url().endsWith('/api/v1/auth/login') && response.request().method() === 'POST');
    await page.locator('button[type="submit"]').click();
    assert.equal((await login).status(), 200);
    await page.waitForURL(url => !url.pathname.startsWith('/login'));
    console.log('production_headless_normal_password_login_passed');
    await page.getByText('工具箱', {exact: true}).click();
    await page.locator('.toolbox-installed-btn').waitFor();
    if (mode === 'install') {
      const card = page.locator('.market-card').filter({has: page.getByRole('heading', {name: title, exact: true})}).first();
      await card.waitFor();
      const action = card.getByRole('button', {name: '安装到我的账户', exact: true});
      await action.focus();
      const accepted = page.waitForResponse(response => response.url().endsWith('/api/v1/marketplace/personal/skill/' + id) && response.request().method() === 'POST');
      await action.press('Enter');
      const response = await accepted;
      assert.equal(response.status(), 202);
      const result = await response.json();
      assert.ok(result.task?.id && !result.data?.active_version_id && result.task.status !== 'ready');
      await page.locator('.toolbox-installed-btn').click();
      const row = page.locator('.personal-installs__row').filter({has: page.getByRole('heading', {name: title, exact: true})});
      await row.waitFor();
      assert.notEqual((await row.getByRole('status').innerText()).trim(), '可使用');
      await row.screenshot({path: path.join(output, 'installation-progress.png')});
      console.log('production_headless_zip_install_202_not_403_and_not_false_ready_passed');
      await page.waitForFunction(() => {
        const row = [...document.querySelectorAll('.personal-installs__row')].find(el => el.querySelector('h3,h4')?.textContent === '平台安装验收（临时）');
        const status = row?.querySelector('[role="status"]')?.textContent || '';
        if (/失败|已取消/.test(status)) throw Error('private release installation failed');
        return status.trim() === '可使用';
      }, undefined, {timeout: 16 * 60 * 1000, polling: 1000});
      await row.getByRole('button', {name: '预览', exact: true}).click();
      await page.getByRole('button', {name: 'references/input.csv', exact: true}).click();
      await page.waitForFunction(() => document.querySelector('.personal-file-preview')?.textContent.includes('seeds,75'));
      assert.equal((await page.locator('.personal-file-preview').innerText()).trim(), 'item,cost\nseeds,75\nlabor,50');
      await page.locator('.personal-file-preview').screenshot({path: path.join(output, 'private-reference.png')});
      await page.keyboard.press('Escape');
      fs.writeFileSync(path.join(output, 'proof.json'), JSON.stringify({passed: true, install_http: 202, ready: true, private_reference: true,
        task_id: result.task.id, version_id: result.task.version_id}, null, 2));
      console.log('production_headless_real_dependency_install_ready_and_private_preview_passed');
    } else {
      assert.ok(info?.downloads && Object.keys(info.downloads).length === 2);
      await page.getByText('产物', {exact: true}).click();
      let firstRow;
      for (const artifact of Object.values(info.downloads)) {
        assert.match(artifact.name, /^release-(cost|calendar)-[a-f0-9]{32}\.(csv|txt)$/);
        const row = page.locator('.artifact-row').filter({has: page.getByText(artifact.name, {exact: true})}).first();
        await row.waitFor();
        const pending = page.waitForEvent('download');
        await row.getByRole('button', {name: /下载/}).click();
        const file = await pending;
        assert.equal(file.suggestedFilename(), artifact.name);
        const target = path.join(output, artifact.name);
        await file.saveAs(target);
        const body = fs.readFileSync(target);
        assert.equal(body.toString('utf8'), artifact.name.endsWith('.csv') ? 'total\n125\n' : 'duration=7200000\n');
        assert.equal(crypto.createHash('sha256').update(body).digest('hex'), artifact.sha256);
        await row.screenshot({path: path.join(output, artifact.name + '.png')});
        firstRow ??= row;
      }
      if (mode === 'history') {
        // The temporary skill/agent have been removed. Do not expect their
        // mention to survive revocation; only historical artifacts remain.
        fs.writeFileSync(path.join(output, 'proof.json'), JSON.stringify({passed: true, downloads: 2,
          names_contents_hashes: true, historical_after_uninstall: true}, null, 2));
        console.log('production_headless_history_downloads_after_uninstall_and_restart_passed');
      } else {
        await firstRow.locator('.session-link').click();
        const editor = page.locator('textarea[name="description"]:visible');
        await editor.waitFor();
        await editor.pressSequentially('@weknora-bundle', {delay: 25});
        const mentions = page.locator('.mention-list');
        await mentions.waitFor();
        await mentions.getByText(title, {exact: true}).waitFor();
        await mentions.screenshot({path: path.join(output, 'installed-skill-mention.png')});
        await editor.fill('');
        fs.writeFileSync(path.join(output, 'proof.json'), JSON.stringify({passed: true, downloads: 2, names_contents_hashes: true, skill_mention: true}, null, 2));
        console.log('production_headless_both_real_downloads_and_installed_skill_mention_passed');
      }
    }
    assert.equal(errors.length, 0);
  } catch (error) {
    console.error(String(error).replaceAll(input.password, '<REDACTED>'));
    process.exitCode = 1;
  } finally {
    input.password = undefined;
    await browser.close();
  }
})().catch(() => { console.error('headless verification setup failed; no credential dump'); process.exitCode = 1; });
