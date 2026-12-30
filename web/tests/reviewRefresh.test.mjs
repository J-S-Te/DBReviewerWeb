import test from 'node:test';
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { existsSync } from 'node:fs';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const browser = [process.env.CHROME_BIN, '/usr/bin/google-chrome', '/usr/bin/chromium',
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'].find(path => path && existsSync(path));

// 在真实页面中模拟同源只读接口，保留浏览器的焦点、滚动和对话框行为。
function fixture() {
  const id = n => '00000000-0000-0000-0000-' + String(n).padStart(12, '0');
  const reports = Array.from({ length: 16 }, (_, i) => ({
    id: id(i), systemName: '报告' + i, status: 'pending_initial',
    fileName: '报告' + i + '.pdf', kind: 'report_file', size: 100,
    uploadedAt: '2026-12-01T00:00:00Z', latestRunStatus: 'PARSING',
  }));
  const actor = { id: id(90), roleCode: 'ROLE_SYS_ADMIN', name: '测试账号', dataScope: 'ALL',
    permissions: ['admin.grade.report.audit'], pages: ['/review'], mustChangePassword: false };
  const api = window.api = { reports, actor, checks: 0, status: 200, files: [reports[0]] };
  window.fetch = async url => {
    if (url.endsWith('/context')) {
      api.checks++;
      if (api.offline) throw new TypeError('offline');
      return Response.json(actor);
    }
    if (url.endsWith('/screen-watermark')) return Response.json({});
    if (url.endsWith('/attachments')) return Response.json({ items: api.files });
    if (url.endsWith('/review-history')) return Response.json({ items: [] });
    if (url.endsWith(id(0))) return Response.json(reports[0]);
    api.query = url;
    const response = Response.json({ items: reports }, { status: api.status });
    if (api.wait) {
      api.waiting = true;
      await api.wait;
      api.waiting = false;
    }
    return response;
  };
  const interval = window.setInterval;
  window.setInterval = (fn, delay, ...args) => {
    if (delay !== 60000) return interval(fn, delay, ...args);
    api.tick = fn;
    return 1;
  };
}

async function exercise() {
  const check = (ok, message) => { if (!ok) throw new Error(message); };
  async function until(ready, message) {
    const deadline = performance.now() + 10000;
    while (!ready()) {
      check(performance.now() < deadline, message);
      await new Promise(resolve => setTimeout(resolve, 20));
    }
  }
  const $ = selector => document.querySelector(selector);
  const { api } = window;
  await until(() => $('#content[aria-busy="false"] [data-record]') && api.tick, '工作台首屏未就绪');
  const independent = Boolean(document.body.dataset.reviewReadApi);
  if (!independent) $('[data-detail-tab="materials"]').click();
  const filter = $('#report-status');
  filter.value = independent ? 'REVIEWING' : 'approved';
  filter.dispatchEvent(new Event('change', { bubbles: true }));
  const input = $('#report-keyword');
  input.focus();
  input.value = '未提交';
  input.setSelectionRange(1, 2);
  input.dispatchEvent(new Event('input', { bubbles: true }));
  const list = $('#report-list-scroll') || $('.table-scroll');
  const style = document.createElement('style');
  style.textContent = '#report-list-scroll, .table-scroll { height:70px!important; max-height:70px!important; overflow:auto!important }';
  document.head.append(style);
  list.scrollTop = 40;
  const top = list.scrollTop;
  const rows = () => Array.from(list.querySelectorAll('[data-record]'));
  const original = rows();
  let mutations = 0;
  new MutationObserver(records => mutations += records.length).observe($('#content'),
    { childList: true, subtree: true, attributes: true, characterData: true });
  const before = api.checks;
  document.dispatchEvent(new Event('visibilitychange'));
  window.dispatchEvent(new Event('focus'));
  await until(() => api.checks > before, '重新聚焦没有发起校验');
  // 跨过合并窗口，检查延迟触发的第二次请求。
  await new Promise(resolve => setTimeout(resolve, 250));
  check(api.checks === before + 1 && mutations === 0, '重新聚焦应合并校验，无变化时不改动内容');
  check(!api.query.includes('q=') && !api.query.includes('status='), '后台请求不提交输入草稿');

  Object.defineProperty(document, 'hidden', { configurable: true, value: true });
  await api.tick();
  delete document.hidden;
  check(api.checks === before + 1, '隐藏页面不轮询');

  let release;
  api.wait = new Promise(resolve => { release = resolve; });
  const inflight = api.tick();
  await until(() => api.waiting, '目录请求未进入等待状态');
  await api.tick();
  check(api.checks === before + 2 && mutations === 0, '请求在途时保留原画面且不重复请求');
  api.reports[1].systemName = '已更新';
  api.reports[1].fileName = '已更新.pdf';
  api.reports[1].latestRunStatus = 'COMPLETED';
  api.reports[1].status = 'approved';
  release();
  await inflight;
  await api.tick();
  check(rows()[1].textContent.includes('已更新') && rows()[0] === original[0], '变更只更新对应记录');
  if (independent) check($('.stats-grid').lastElementChild.querySelector('.stat-value').textContent === '1', '同步更新审核进度统计');
  check(filter === $('#report-status') && filter.value === (independent ? 'REVIEWING' : 'approved'), '保留筛选草稿');
  check(top > 0 && list.scrollTop === top && document.activeElement === input &&
    input.value === '未提交' && input.selectionStart === 1 && input.selectionEnd === 2, '保留焦点、选区与滚动位置');
  if (independent) {
    api.reports[0].latestRunStatus = 'COMPLETED_WITH_GAPS';
    await api.tick();
    check(rows().slice(0, 2).every(row => row.querySelector('.badge.green')?.textContent === '审核完成'), '两种完成状态显示相同的标签和颜色');
    check([...filter.options].filter(option => option.text === '审核完成').length === 1 && !filter.textContent.includes('缺口'), '审核完成筛选项唯一');
    const completed = $('.stats-grid').lastElementChild;
    check(completed.textContent.includes('审核完成') && completed.querySelector('.stat-value').textContent === '2', '两类完成记录合并计数');
  }
  api.reports.splice(2, 1);
  await api.tick();
  check(rows()[2] === original[3] && !original[2].isConnected, '删除记录时保留其他行的节点');

  if (!independent) $('[data-file]').click();
  api.reports[1].size++;
  await api.tick();
  if (!independent) check($('#m8-dialog').open, '列表更新不打断材料查看');
  api.status = 503;
  await api.tick();
  check(original[0].isConnected && $('#checked-at').textContent.includes('失败'), '暂时失败应保留结果并提示');
  if (!independent) check($('#m8-dialog').open, '后台刷新不应打断材料查看');
  api.status = 200;
  api.offline = true;
  await api.tick();
  check(original[0].isConnected && $('#checked-at').textContent.includes('失败'), '断网不清空页面');
  api.offline = false;
  api.actor.id = '另一个账号';
  api.wait = new Promise(resolve => { release = resolve; });
  const previous = api.tick();
  await until(() => api.waiting, '账号切换后未读取新目录');
  check(!original[0].isConnected && !$('#m8-dialog').open, '新账号目录返回前移除旧账号数据');
  api.wait = null;
  api.reports[1].systemName = '最新目录';
  api.reports[1].fileName = '最新目录.pdf';
  window.dispatchEvent(new StorageEvent('storage', { key: 'grade-business.auth-change' }));
  await until(() => $('#content').textContent.includes('最新目录'), '账号变更后新目录未显示');
  release();
  await previous;
  check($('#content').textContent.includes('最新目录'), '已取消的旧请求不能覆盖新结果');
  api.status = 403;
  await api.tick();
  check(!$('#content').textContent.includes('最新目录') && !$('#platform-error').hidden, '撤权后立即清空');
}

for (const standalone of [false, true]) {
  test((standalone ? '独立' : '合并') + '工作台静默增量刷新', { skip: !browser && '未安装 Chrome' }, async () => {
    const profile = await mkdtemp(join(tmpdir(), 'review-refresh-'));
    const result = Promise.withResolvers();
    const files = new Map();
    for (const name of ['review/integrated.html', 'review/review-platform.mjs', 'review/styles.css',
      'assets/screen-watermark-v1.mjs', 'assets/screen-watermark-v3.mjs']) {
      files.set('/' + name, await readFile(new URL('../public/' + name, import.meta.url), 'utf8'));
    }
    let html = files.get('/review/integrated.html');
    if (standalone) html = html.replace('<body ', '<body data-review-read-api="/api/v1/ai-review/read" ');
    // 由浏览器主动回报断言结果，避免虚拟时钟先于动态模块和接口响应结束。
    html = html.replace('</body>', `<script>(${fixture})();
      const report = message => navigator.sendBeacon('/result', message);
      window.onload = () => (${exercise})().then(() => report('通过'), e => report(e.stack || e.message));
      </script></body>`);
    files.set('/review/', html);
    const server = createServer((req, res) => {
      if (req.method === 'POST' && req.url === '/result') {
        let message = '';
        req.setEncoding('utf8');
        req.on('data', chunk => { message += chunk; });
        req.on('end', () => { res.writeHead(204).end(); result.resolve(message); });
        return;
      }
      const path = req.url.replace(/^\/review-app\//, '/');
      if (!files.has(path)) return res.writeHead(404).end();
      const type = path.endsWith('.mjs') ? 'text/javascript' : path.endsWith('.css') ? 'text/css' : 'text/html';
      res.writeHead(200, { 'Content-Type': type + '; charset=utf-8' }).end(files.get(path));
    });
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    const route = standalone ? '#dashboard' : '#reports?report=00000000-0000-0000-0000-000000000000';
    const chrome = spawn(browser, [
      '--headless', '--window-size=1440,960', '--disable-background-networking', '--no-first-run',
      '--user-data-dir=' + profile, 'http://127.0.0.1:' + server.address().port + '/review/' + route,
    ], { stdio: 'ignore', timeout: 60000 });
    const closed = once(chrome, 'close');
    try {
      const message = await Promise.race([
        result.promise,
        closed.then(([code, signal]) => `浏览器未回报结果就退出，退出码或信号为 ${code ?? signal}`),
      ]);
      assert.equal(message, '通过');
    } finally {
      chrome.kill();
      await closed;
      server.close();
      await rm(profile, { recursive: true, force: true, maxRetries: 3 });
    }
  });
}
