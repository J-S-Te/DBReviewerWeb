// 审核工作台复用监管平台的会话，报告原件和审核结果在智能对照审阅页展示。

const independent = typeof document !== 'undefined' &&
  document.body?.dataset.reviewReadApi === '/api/v1/ai-review/read';
const readBase = independent ? '/api/v1/ai-review/read' : '/api/v1';

const uuid = /^[a-f\d]{8}-[a-f\d]{4}-[a-f\d]{4}-[a-f\d]{4}-[a-f\d]{12}$/i;
const isRecord = value => typeof value === 'object' && value !== null && !Array.isArray(value);
export const statusNames = Object.freeze({ draft: '草稿', pending_initial: '待初审', pending_final: '待终审', approved: '已通过', returned: '退回补正', withdrawn: '已撤回' });
export const categories = Object.freeze({ regulation: '法律法规', standard: '标准规范', vulnerability: '漏洞知识', case: '案例参考', template: '材料模板' });
export const navigation = Object.freeze([
  ['dashboard', '工作台', 'grid'], ['reports', '报告管理', 'file'], ['upload', independent ? '报告材料' : '报告接入', 'upload'],
  ['execution', '审核执行', 'scan'], ['results', '结果总览', 'chart'], ['issues', '问题与证据', 'alert'],
  ['review', '人工复核', 'user'], ['rules', '规则与依据', 'book'], ['history', '操作记录', 'history'], ['permissions', '用户与权限', 'shield'],
]);
const routeNames = new Set(navigation.map(item => item[0]));
const navigationGroups = independent ? [
  ['main-nav', ['dashboard', 'reports']],
  ['manage-nav', ['rules', 'permissions']],
] : [
  ['main-nav', ['dashboard', 'reports', 'upload', 'review']],
  ['ai-nav', ['execution', 'results', 'issues']],
  ['manage-nav', ['rules', 'history', 'permissions']],
];
const reportAuditPermission = 'admin.grade.report.audit';
const caseEditPermission = 'admin.grade.case.edit';
const reviewUploadPath = '/reports/review-upload';
const uploadStates = Object.freeze({
  NEW: '未审核', QUEUED: '排队中', PARSING: '解析中', REVIEWING: '审核中', VALIDATING: '结果校验中',
  COMPLETED: '审核完成', COMPLETED_WITH_GAPS: '审核完成', FAILED: '审核失败',
  CANCELLED: '已取消', INTERRUPTED: '已中断',
});
const completedStatuses = ['COMPLETED', 'COMPLETED_WITH_GAPS'];
const activeUploadStatuses = ['QUEUED', 'PARSING', 'REVIEWING', 'VALIDATING'];
const uploadFilters = Object.entries(uploadStates).filter(([status]) => status !== 'COMPLETED_WITH_GAPS');
const roleLabels = { ROLE_SYS_ADMIN: '系统管理员', ROLE_REGULATOR: '监管员' };
const reportTabs = [['overview', '报告信息'], ['materials', '报告材料'], ['events', '办理记录']];
const actionNames = { create: '创建报告', edit: '编辑报告', submit: '提交审核', approve: '审核通过', return_for_correction: '退回补正', withdraw: '撤回', initial_approve: '初审通过', final_approve: '终审通过' };
const materialNames = { report_file: '测评报告', supporting: '配套材料', remediation_plan: '整改规划', assessment_conclusion: '等级测评结论', issues_recommendations: '主要安全问题及整改建议', cover_basic_statement: '报告封面、基本信息表和声明', cloud_extension: '测评结论扩展表（云计算）', big_data_extension: '测评结论扩展表（大数据）', major_risk_recommendations: '重大风险隐患整改建议', report: '测评报告' };

// escapeHTML 用于所有服务端文字，正文和来源始终按纯文本展示。
export const escapeHTML = value => String(value ?? '').replace(/[&<>"']/g, ch => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
export function casePath(id) {
  if (typeof id !== 'string' || !uuid.test(id)) throw new Error('报告标识无效');
  return '/reports/' + encodeURIComponent(id);
}
export function attachmentPath(report, id) {
  if (typeof id !== 'string' || !uuid.test(id)) throw new Error('材料标识无效');
  return casePath(report) + '/attachments/' + encodeURIComponent(id);
}
// 用途 为当前审核服务生成受报告权限保护的下载地址。
// 参数 report 为报告标识，id 为该报告的材料标识。
// 返回值 同源下载路径，任一标识无效时抛出错误。
export function attachmentDownload(report, id) {
  return readBase + attachmentPath(report, id);
}
export function knowledgePath(id) {
  if (typeof id !== 'string' || !uuid.test(id)) throw new Error('知识条目标识无效');
  return '/knowledge/' + encodeURIComponent(id);
}
function validText(value, maximum) {
  return typeof value === 'string' && [...value].length <= maximum && !value.includes('\0');
}
// 审核批次标识由后端生成，允许 UUID 或短横线、下划线连接的编码。
const runID = /^[A-Za-z0-9_-]{1,64}$/;
// 用途 独立部署查询授权范围内的上传目录，合并运行沿用平台查询。
// 参数 keyword 为关键词，status 为对应目录的状态，cursor 为分页游标。
// 返回值 当前目录的相对查询路径，非法条件抛出错误。
export function reportQuery({ keyword = '', status = '', cursor = '' } = {}) {
  const validStatus = status === '' || Object.hasOwn(independent ? uploadStates : statusNames, status);
  if (!validText(keyword, 120) || !validText(cursor, 2048) ||
      (independent && cursor && !uuid.test(cursor)) ||
      typeof status !== 'string' || status === 'withdrawn' || !validStatus) throw new Error('查询条件无效');
  const query = new URLSearchParams({ limit: '20' });
  for (const [key, value] of Object.entries({ q: keyword, status, cursor })) if (value) query.set(key, value);
  return (independent ? '/ai-review/uploads?' : '/reports?') + query;
}
// 后端已原生将 status=COMPLETED 合并查询 COMPLETED 与 COMPLETED_WITH_GAPS，前端直接发起单次请求。
export async function requestReports(filters, signal) {
  return request(reportQuery(filters), signal);
}

export function knowledgeQuery({ keyword = '', category = '', cursor = '' } = {}) {
  if (!validText(keyword, 120) || !validText(cursor, 2048) || typeof category !== 'string' || (category && !Object.hasOwn(categories, category))) throw new Error('知识库查询条件无效');
  const query = new URLSearchParams({ limit: '20', status: 'active' });
  for (const [key, value] of Object.entries({ q: keyword, category, cursor })) if (value) query.set(key, value);
  return '/knowledge?' + query;
}
export function readPage(value) {
  if (!value || !Array.isArray(value.items) || (value.nextCursor !== undefined && typeof value.nextCursor !== 'string')) throw new Error('平台返回了无效分页数据');
  return value;
}
// 用途 按平台会话的页面和报告审核权限校验当前身份。
// 参数 value 为同源会话接口返回的数据。
// 返回值 已验证的会话，或表示权限、改密、范围不完整的错误。
export function readActor(value) {
  if (value?.mustChangePassword === true) {
    const error = new Error('请先完成首次密码修改');
    error.code = 'password_change_required';
    throw error;
  }
  for (const key of ['pages', 'permissions']) {
    if (!Array.isArray(value?.[key]) || value[key].some(item => typeof item !== 'string')) {
      throw new Error('平台返回了无效会话权限');
    }
  }
  if (!value.pages.includes('/review') || !value.permissions.includes(reportAuditPermission)) {
    const error = new Error('当前账号无权进入 AI 智能审核');
    error.status = 403;
    throw error;
  }
  const scoped = value.dataScope === 'AREA';
  if ((value.dataScope !== 'ALL' && !scoped) || typeof value.name !== 'string' ||
      typeof value.roleCode !== 'string' || typeof value.mustChangePassword !== 'boolean' ||
      (scoped && (typeof value.areaCode !== 'string' || !value.areaCode.trim()))) {
    throw new Error('平台未返回有效的账号或数据范围，请重新校验');
  }
  return value;
}
export function readReport(value, expectedID) {
  casePath(value?.id);
  if ((expectedID && value.id !== expectedID) || typeof value.systemName !== 'string' || typeof value.status !== 'string') throw new Error('平台返回了无效报告数据');
  return value;
}
// 用途 根据主系统会话权限及报告当前动作判定材料维护和报告审核入口。
// 参数 actor 为已验证的平台身份，report 为已授权读取的报告详情。
// 返回值 当前报告是否可编辑及可审核。
export function reportOperations(actor, report) {
  const permissions = actor?.permissions ?? [];
  const actions = Array.isArray(report?.allowedActions) ? report.allowedActions : [];
  return {
    edit: permissions.includes(caseEditPermission) && actions.includes('edit'),
    audit: permissions.includes(reportAuditPermission) &&
      actions.some(action => action === 'approve' || action === 'return_for_correction'),
  };
}
// 用途 按平台权限判断工作台是否可以打开报告上传。
// 参数 actor 为已验证的平台会话。
// 返回值 具备测评管理入口和写权限时为真。
export function canUploadReport(actor) {
  return Boolean(actor?.pages?.includes('/reports') && actor.permissions?.includes(caseEditPermission));
}
// 用途 仅在合并运行时按平台权限提供备案材料审阅入口。
// 参数 actor 为同源会话校验后的用户权限。
// 返回值 监管备案列表路径，独立部署或无权限时为空。
export function filingWorkbenchPath(actor) {
  if (independent) return;
  if (actor?.pages?.includes('/filings') && actor.permissions?.includes('admin.grade.filing.audit')) return '/filings';
}
export function readAttachments(value) {
  const page = readPage(value);
  for (const item of page.items) {
    if (!item || typeof item.id !== 'string' || !uuid.test(item.id) || typeof item.fileName !== 'string' || typeof item.kind !== 'string' || !Number.isSafeInteger(item.size) || item.size < 0) throw new Error('平台返回了无效材料数据');
  }
  return page.items;
}
export function readHistory(value) {
  const page = readPage(value);
  for (const event of page.items) {
    if (!event || ['action', 'operator', 'occurredAt', 'fromStatus', 'toStatus'].some(key => typeof event[key] !== 'string') || (event.comment !== undefined && typeof event.comment !== 'string') || !Number.isFinite(Date.parse(event.occurredAt))) throw new Error('平台返回了无效办理记录');
  }
  return page.items;
}
// canAnnotate 仅向平台中具备数据中心权限的系统管理员开放标注工作台。
export function canAnnotate(actor) {
  return actor?.roleCode === 'ROLE_SYS_ADMIN' && actor.pages?.includes('/system/dataset') === true;
}
export function routeHref(name, reportID = '') {
  if (name === 'annotation') return '#annotation';
  if (!routeNames.has(name)) throw new Error('页面不存在');
  if (reportID) casePath(reportID);
  return '#' + name + (reportID ? '?report=' + encodeURIComponent(reportID) : '');
}
// 用途 打开同一份报告的智能对照审阅页。
// 参数 reportID 为当前已授权报告的 UUID。
// 返回值 带报告上下文的站内链接 HTML。
export function evidenceEntry(reportID) {
  return link('智能对照审阅', casePath(reportID) + '/ai-review', true);
}

// 用途 解析工作台导航，独立目录不接受旧的正式报告上下文。
// 参数 hash 为当前地址片段。
// 返回值 有效页面和报告标识，非法标识抛出错误。
export function parseRoute(hash = '') {
  const [name = '', query = ''] = hash.replace(/^#/, '').split('?');
  if (name === 'annotation') return { name, reportID: '' };
  const reportID = new URLSearchParams(query).get('report') || '';
  if (reportID) casePath(reportID);
  if (independent && (reportID || (routeNames.has(name) &&
      !navigationGroups.some(([, names]) => names.includes(name))))) {
    return { name: 'reports', reportID: '' };
  }
  return { name: routeNames.has(name) ? name : 'dashboard', reportID };
}
// pageMetrics 仅汇总当前已返回页面，不能冒充全辖区统计或 AI 结果。
export function pageMetrics(items) {
  return { total: items.length, initial: items.filter(item => item.status === 'pending_initial').length, final: items.filter(item => item.status === 'pending_final').length, approved: items.filter(item => item.status === 'approved').length };
}
export function levelName(value) {
  const names = { '1': '第一级', '2': '第二级', '3': '第三级', '4': '第四级', '5': '第五级' };
  return typeof value === 'string' && Object.hasOwn(names, value) ? names[value] : value;
}
export function formatDate(value) {
  const date = new Date(value);
  return value && Number.isFinite(date.valueOf()) ? date.toLocaleString('zh-CN', { hour12: false, timeZone: 'Asia/Shanghai' }) : '未提供';
}
export function formatSize(value) {
  if (!Number.isSafeInteger(value) || value < 0) return '未提供';
  return value >= 1048576 ? (value / 1048576).toFixed(1) + ' MiB' : value >= 1024 ? (value / 1024).toFixed(1) + ' KiB' : value + ' B';
}
// 用途 以平台会话发起同源 JSON 请求，只放行审核工作台登记过的读取路径与判定写入路径。
// 参数 path 为 /api/v1 之后的路径，signal 用于取消，options.method 为 GET 或 POST，options.body 为写入的 JSON 对象。
// 返回值 解析后的 JSON；路径未登记、响应非 JSON 或失败时抛出带状态码的错误。
export async function request(path, signal, { method = 'GET', body } = {}) {
  if (typeof path !== 'string' || !path.startsWith('/') || path.startsWith('//') || /[\r\n#\\]/.test(path)) throw new Error('请求地址无效');
  const resource = path.split('?')[0];
  const parts = resource.split('/');
  const detail = parts.length >= 3 && uuid.test(parts[2]);
  const reportRead = detail && parts[1] === 'reports' && (parts.length === 3 || (parts.length === 4 && ['attachments', 'review-history'].includes(parts[3])) ||
    (parts.length === 6 && parts[3] === 'ai-review' && parts[4] === 'runs' && parts[5] === 'latest'));
  const knowledgeRead = detail && parts[1] === 'knowledge' && parts.length === 3;
  // 人工判定是工作台唯一的写请求，且只能写到某一批次之下。
  const decisionWrite = detail && parts[1] === 'reports' && parts.length === 7 && parts[3] === 'ai-review' &&
    parts[4] === 'runs' && runID.test(parts[5]) && parts[6] === 'decisions';
  const directory = independent ? '/ai-review/uploads' : '/reports';
  const readAllowed = ['/ai-review/context', directory, '/knowledge'].includes(resource) || reportRead || knowledgeRead;
  if (!['GET', 'POST'].includes(method)) throw new Error('请求地址无效');
  if (method === 'POST' ? !decisionWrite || !isRecord(body) : !readAllowed) throw new Error('请求地址无效');
  const headers = method === 'POST' ? { Accept: 'application/json', 'Content-Type': 'application/json' } : { Accept: 'application/json' };
  const base = method === 'GET' && !parts.includes('ai-review') ? readBase : '/api/v1';
  const response = await fetch(base + path, { credentials: 'same-origin', cache: 'no-store', redirect: 'error', signal, headers,
    ...(method === 'POST' ? { method, body: JSON.stringify(body) } : {}) }).catch(error => {
    if (error.name === 'AbortError') throw error;
    throw new Error('网络连接失败，请稍后重试', { cause: error });
  });
  const value = await response.json().catch(() => null);
  if (!response.ok) {
    const error = new Error(typeof value?.message === 'string' ? value.message : '平台服务暂时不可用，请稍后重试');
    error.status = response.status;
    error.code = value?.code;
    throw error;
  }
  if (!value || typeof value !== 'object') throw new Error('平台响应格式无效，请刷新重试');
  return value;
}

const icons = {
  annotation: '<path d="M8 4H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2h-3M8 14l3 3 5-6"/><rect x="8" y="2" width="8" height="5" rx="2"/>',
  grid: '<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/>',
  file: '<path d="M14 3H5v18h14V8zM14 3v6h5M8 13h8m-8 4h6"/>', upload: '<path d="M12 16V3m-5 5 5-5 5 5M4 16v5h16v-5"/>',
  scan: '<path d="M8 3H3v5m13-5h5v5M3 16v5h5m13-5v5h-5M7 8h10M7 12h10m-10 4h6"/>', chart: '<path d="M4 3v17h17M8 15v-4m5 4V7m5 8V4"/>',
  alert: '<path d="m12 3 10 18H2zM12 9v5m0 3v.2"/>', user: '<circle cx="12" cy="7" r="4"/><path d="M4 21v-3a8 8 0 0 1 16 0v3"/>',
  book: '<path d="M12 5v16M12 5C9 2 5 3 2 4v16c3-1 7-2 10 1 3-3 7-2 10-1V4c-3-1-7-2-10 1z"/>', history: '<path d="M3 10a9 9 0 1 1 2 8M3 3v7h7m2-4v6l4 2"/>',
  shield: '<path d="m12 3 8 3v6c0 5-5 8-8 10-3-2-8-5-8-10V6z"/><path d="m8 12 3 3 5-6"/>',
};
const icon = name => `<svg class="icon" viewBox="0 0 24 24" aria-hidden="true">${icons[name] || icons.file}</svg>`;
const badge = (text, tone = '') => `<span class="badge ${tone}">${escapeHTML(text)}</span>`;
const statusTones = { pending_initial: 'blue', pending_final: 'm8-purple', approved: 'green', returned: 'orange' };
// 用途 为平台办理状态渲染带文字的色标。
// 参数 status 为平台返回的状态编码。
// 返回值 已转义的状态标记，未知编码显示未知状态。
const statusBadge = status => badge(statusNames[status] || '未知状态', statusTones[status] || '');
const link = (text, href, primary = false) => `<a class="button ${primary ? 'primary' : ''}" href="${escapeHTML(href)}">${escapeHTML(text)}</a>`;
const empty = (title, text, actions = '', name = 'file') => `<div class="m8-empty">${icon(name)}<h3>${escapeHTML(title)}</h3><p>${escapeHTML(text)}</p>${actions ? `<div class="button-row">${actions}</div>` : ''}</div>`;
const panel = (title, content, extra = '') => `<section class="panel"><div class="panel-heading"><h2>${escapeHTML(title)}</h2>${extra}</div><div class="panel-body">${content}</div></section>`;
const note = text => `<div class="notice">${icon('shield')}<p>${escapeHTML(text)}</p></div>`;
const value = text => escapeHTML(text === undefined || text === null || text === '' ? '未提供' : text);

const optionalCount = value => value === undefined || (Number.isSafeInteger(value) && value >= 0);

// 用途 检查独立上传目录响应，拒绝把正式报告摘要当作审核原件。
// 参数 result 为当前账号的分页响应。
// 返回值 通过校验的分页对象，非法条目或游标抛出错误。
export function readUploadPage(result) {
  const page = readPage(result);
  const items = readAttachments(page);
  const counts = page.counts;
  const validCounts = counts === undefined || (isRecord(counts) &&
    ['total', 'new', 'active', 'completed', 'failed', 'other'].every(key =>
      Number.isSafeInteger(counts[key]) && counts[key] >= 0));
  if (!validCounts || (page.nextCursor && !uuid.test(page.nextCursor)) || items.some(item =>
    item.kind !== 'report_file' || !/\.pdf$/i.test(item.fileName) ||
    !Number.isFinite(Date.parse(item.uploadedAt)) ||
    (item.uploaderName !== undefined && typeof item.uploaderName !== 'string') ||
    (item.areaName !== undefined && typeof item.areaName !== 'string') ||
    (item.latestRunStatus !== undefined && !Object.hasOwn(uploadStates, item.latestRunStatus)) ||
    !optionalCount(item.p0Count) || !optionalCount(item.p1Count) || !optionalCount(item.p2Count) ||
    !optionalCount(item.reviewQueueCount) || !optionalCount(item.reviewedCount))) {
    throw new Error('独立报告记录格式无效');
  }
  return page;
}

function uploadScopeLabel(actor) {
  return actor.dataScope === 'ALL' ? '全部独立上传报告' : '辖区内的独立上传报告';
}

// 用途 为已完成的独立上传报告渲染问题级别与人工复核摘要，不暴露缺口字段。
// 参数 item 为已通过目录校验的独立报告摘要。
// 返回值 安全转义的摘要单元格 HTML。
function uploadReviewSummary(item) {
  const status = item.latestRunStatus || 'NEW';
  if (!completedStatuses.includes(status) || item.p0Count === undefined) return '<span class="muted">—</span>';
  const p0 = item.p0Count || 0;
  const p1 = item.p1Count || 0;
  const p2 = item.p2Count || 0;
  const rq = item.reviewQueueCount || 0;
  const pills = [];
  if (p0 > 0) pills.push(`<span class="m8-sum-pill p0">P0 ${p0}</span>`);
  if (p1 > 0) pills.push(`<span class="m8-sum-pill p1">P1 ${p1}</span>`);
  if (p2 > 0) pills.push(`<span class="m8-sum-pill p2">P2 ${p2}</span>`);
  if (rq > 0) pills.push(`<span class="m8-sum-pill rq">待核实 ${rq}</span>`);
  if (!pills.length) pills.push('<span class="m8-sum-pill ok">无正式问题</span>');
  const totalItems = p0 + p1 + p2 + rq;
  const progress = totalItems > 0 && item.reviewedCount !== undefined
    ? `<small>已复核 ${Math.min(item.reviewedCount, totalItems)} / ${totalItems}</small>` : '';
  return `<div class="m8-summary-pills">${pills.join('')}</div>${progress}`;
}

// 用途 展示授权范围内的原件、最近审核状态与问题复核摘要，使用独立审阅入口。
// 参数 items 为已通过上传目录校验的记录。
// 返回值 安全转义的报告表格。
export function uploadTable(items) {
  const rows = items.map(item => {
    const status = item.latestRunStatus || 'NEW';
    const submitted = status === 'FAILED' && item.latestRunAt
      ? `<small>失败批次提交于 ${formatDate(item.latestRunAt)}</small>` : '';
    const tone = completedStatuses.includes(status) ? 'green'
      : activeUploadStatuses.includes(status) ? 'blue'
      : (status === 'FAILED' || status === 'INTERRUPTED') ? 'orange' : '';
    const path = reviewUploadPath + '/' + encodeURIComponent(item.id) + '/ai-review';
    const originalLink = `<a class="button" href="/api/v1/ai-review/uploads/${escapeHTML(item.id)}/pdf" target="_blank" rel="noopener">原件</a>`;
    return `<tr data-record="${escapeHTML(item.id)}"><td><strong>${value(item.fileName)}</strong><small>${formatSize(item.size)}</small></td>
      <td>${value(item.areaName || '未分配辖区')}<small>${value(item.uploaderName)}</small></td>
      <td>${formatDate(item.uploadedAt)}</td><td>${badge(uploadStates[status], tone)}${submitted}</td>
      <td>${uploadReviewSummary(item)}</td>
      <td>${link('打开审阅', path)} ${originalLink}</td></tr>`;
  });
  return `<div class="table-scroll"><table class="m8-report-table">
    <thead><tr><th>报告文件</th><th>上传辖区及上传人</th><th>上传时间</th><th>最近审核状态</th><th>发现与复核</th><th>操作</th></tr></thead>
    <tbody>${rows.join('')}</tbody></table></div>`;
}

if (typeof document !== 'undefined' && document.body.dataset.page === 'platform-review') {
  const el = id => document.getElementById(id);
  if (independent) {
    el('main-nav-label').textContent = '报告审核';
    el('ai-nav').closest('section').hidden = true;
    el('manage-nav-label').textContent = '依据与权限';
  }
  const compactNavigation = window.matchMedia('(max-width:680px)');
  const shell = document.querySelector('.m8-shell');
  const railKey = 'review.navigation=rail';
  /**
   * 用途 在桌面宽度下把侧栏收起为仅图标的导航条，并记住用户选择。
   * 参数 collapsed 为真表示收起；未传时读取上次保存的状态。
   * 返回值 无，窄屏沿用抽屉式导航，不受此状态影响。
   */
  function applyRail(collapsed) {
    const next = typeof collapsed === 'boolean' ? collapsed : localStorage.getItem(railKey) === '1';
    shell.classList.toggle('rail', next);
    const toggle = el('menu-toggle');
    toggle.setAttribute('aria-label', next ? '展开导航' : '收起导航');
    toggle.setAttribute('aria-expanded', String(!next));
    document.getElementById('m8-sidebar').setAttribute('aria-label', next ? '审核导航（已收起，仅图标）' : '审核导航');
    localStorage.setItem(railKey, next ? '1' : '0');
  }
  const compactReports = window.matchMedia('(max-width:1050px)');
  const { createScreenWatermark } = await import(independent
    ? '/review-app/assets/screen-watermark-v3.mjs' : '../assets/screen-watermark-v1.mjs');
  const watermark = createScreenWatermark(document, readBase + '/screen-watermark');
  const state = { actor: null, reports: null, uploadCounts: null, report: null, files: null, events: null, knowledge: null, entry: null, errors: {}, loading: true, cursor: '', previous: [], next: '', filters: { keyword: '', status: '' }, kbCursor: '', kbPrevious: [], kbNext: '', kbFilters: { keyword: '', category: '' }, entryID: '', detailTab: 'overview', resultTab: 'ai', route: { name: 'dashboard', reportID: '' } };
  let generation = 0, controller, timer, activeTimer, resumeTimer, active = false;
  // 手动刷新会先清空页面身份，单独保留上一次已验证会话的登录入口。
  let loginCityCode;
  let reportListScroll = 0, compactListScroll = 0, reportFocus = null;
  const selectedID = () => state.route.reportID;
  const href = name => routeHref(name, selectedID());
  // 用途 绘制各业务页面的统一标题和现有操作区。
  // 参数 title、subtitle 为标题及用途，actions 为已组装的操作标记。
  // 返回值 标题区域的 HTML。
  const heading = (title, subtitle, actions = '') => `<div class="page-heading"><div><h1>${escapeHTML(title)}</h1><p class="muted">${escapeHTML(subtitle)}</p></div>${actions ? `<div class="button-row">${actions}</div>` : ''}</div>`;
  const errorBox = key => state.errors[key] ? `<div class="m8-section-error" role="alert"><strong>暂时无法读取</strong><p>${escapeHTML(state.errors[key])}</p><button type="button" class="button" data-refresh>重试</button></div>` : '';
  const readySelection = () => Boolean(state.report && !state.errors.report);
  const uploadEntry = () => canUploadReport(state.actor) ? link('上传报告', reviewUploadPath, true) : '';
  // 用途 合并运行时才提供平台其他业务的快捷入口。
  // 参数 text 为链接文案，path 为站内路径，primary 控制主按钮样式。
  // 返回值 平台链接，独立审核时为空。
  const platformLink = (text, path, primary = false) => independent ? '' : link(text, path, primary);
  // 用途 根据当前报告可用动作提供原平台办理或详情入口。
  // 参数 无，读取已验证的会话和当前报告。
  // 返回值 原平台报告详情链接，独立审核时为空。
  function platformReportLink() {
    const { edit, audit } = reportOperations(state.actor, state.report);
    const label = edit || audit ? '进入原平台办理' : '查看原平台详情';
    return platformLink(label, casePath(state.report.id), true);
  }
  function selectionPrompt() {
    if (selectedID()) return state.errors.report ? errorBox('report') : empty('正在读取所选报告', '校验当前账号对报告的访问范围…');
    return empty('先选择一份报告', '报告选择会在任务、结果、问题和复核页面之间保留。', link('选择报告', '#reports', true));
  }
  // 用途 展示当前报告及常用入口。
  // 参数 materialsPage 为报告材料入口的路由名称。
  // 返回值 当前报告信息条，尚未读取报告时为空。
  function selectedCard(materialsPage = 'reports') {
    if (!readySelection()) return '';
    const report = state.report;
    return `<section class="m8-selected"><div class="m8-selected-icon">${icon('file')}</div><div class="m8-selected-title"><small>当前报告</small><h2>${value(report.systemName)}</h2><p>${value(report.number)} · ${value(levelName(report.level))}</p></div>${statusBadge(report.status)}<div class="button-row">${link('报告材料', href(materialsPage))}<button type="button" class="text-button" data-clear-selection>切换报告</button></div></section>`;
  }
  function metric(title, count, text, name) {
    return `<div class="stat-card"><div class="stat-title">${icon(name)}<span>${escapeHTML(title)}</span></div><div class="stat-value">${count}</div><div class="stat-foot">${escapeHTML(text)}</div></div>`;
  }
  function pager(knowledge = false) {
    const previous = knowledge ? state.kbPrevious : state.previous;
    const next = knowledge ? state.kbNext : state.next;
    return `<div class="table-footer"><span>第 ${previous.length + 1} 页 · 每页最多 20 条</span><div class="button-row"><button type="button" class="button" data-page="previous" data-collection="${knowledge ? 'knowledge' : 'reports'}" ${!previous.length || state.loading ? 'disabled' : ''}>上一页</button><button type="button" class="button" data-page="next" data-collection="${knowledge ? 'knowledge' : 'reports'}" ${!next || state.loading ? 'disabled' : ''}>下一页</button></div></div>`;
  }
  // 用途 在工作台预览当前查询页的报告。
  // 参数 items 为已验证的报告摘要，compact 控制是否省略等级列。
  // 返回值 目录表格或无匹配记录提示。
  function reportTable(items, compact = false) {
    if (!items.length) return empty('暂无符合条件的报告', '可调整查询条件。独立上传的 PDF 请在上传页查看。', `<button type="button" class="button" data-reset-filter>清空筛选</button>`);
    return `<div class="table-scroll"><table class="m8-report-table"><thead><tr><th>报告 / 系统</th><th>运营单位 / 测评机构</th>${compact ? '' : '<th>等级</th>'}<th>平台办理状态</th><th>操作</th></tr></thead><tbody>${items.map(report => `<tr data-record="${report.id}"${report.id === selectedID() ? ' class="m8-current-row"' : ''}><td><strong>${value(report.systemName)}</strong><small>${value(report.number)}</small></td><td>${value(report.organizationName)}<small>${value(report.assessmentOrg)}</small></td>${compact ? '' : `<td>${value(levelName(report.level))}</td>`}<td>${statusBadge(report.status)}</td><td>${link('查看报告', routeHref('reports', report.id))}</td></tr>`).join('')}</tbody></table></div>`;
  }
  // 用途 绘制报告管理的紧凑目录，并在深链选中相应报告时标记该行。
  // 参数 items 为当前页业务报告。
  // 返回值 可通过键盘或鼠标打开详情的报告目录。
  function reportRows(items) {
    if (!items.length) return empty('暂无符合条件的报告', '可调整关键词或办理状态后重试。', '<button type="button" class="button" data-reset-filter>清空筛选</button>');
    return `<ul class="m8-report-rows" id="report-list-scroll">${items.map(report => {
      const selected = report.id === selectedID();
      return `<li data-record="${report.id}"><a class="m8-report-row${selected ? ' is-selected' : ''}" id="m8-report-link-${report.id}"
        href="${routeHref('reports', report.id)}"${selected ? ' aria-current="true"' : ''}>
        <span class="m8-report-row-summary"><strong>${value(report.systemName)}</strong><small>${value(report.number)} · ${value(levelName(report.level))}</small><small>${value(report.organizationName)}</small></span>
        ${statusBadge(report.status)}
      </a></li>`;
    }).join('')}</ul>`;
  }
  function hasActiveUploads() {
    return Boolean(independent && state.reports?.some(item => activeUploadStatuses.includes(item.latestRunStatus || '')));
  }
  function scheduleActivePoll() {
    clearTimeout(activeTimer);
    if (active && !document.hidden && hasActiveUploads()) {
      activeTimer = setTimeout(refreshVisible, 10000);
    }
  }
  // 用途 独立模式优先使用后端授权范围统计，降级时按当前页汇总，支持点击统计卡快速筛选。
  // 参数 无，读取已加载的独立目录与汇总计数。
  // 返回值 五张统计卡片（末卡保持为「审核完成」），加载或出错时不显示虚假计数。
  function uploadMetrics() {
    const server = state.uploadCounts;
    const foot = server ? (state.filters.keyword ? '当前关键词范围' : '授权范围内') : '当前页';
    const cards = [
      ['报告总数', null, 'total', '', 'file'],
      ['未审核', ['NEW'], 'new', 'NEW', 'history'],
      ['进行中', activeUploadStatuses, 'active', null, 'scan'],
      ['审核失败', ['FAILED'], 'failed', 'FAILED', 'alert'],
      [uploadStates.COMPLETED, completedStatuses, 'completed', 'COMPLETED', 'chart'],
    ];
    return '<div class="stats-grid five-cols">' + cards.map(([title, statuses, key, filterStatus, symbol]) => {
      const count = server ? server[key]
        : state.reports?.filter(item => !statuses || statuses.includes(item.latestRunStatus || 'NEW')).length;
      const activeCard = filterStatus !== null && state.filters.status === filterStatus;
      if (filterStatus === null) return metric(title, count ?? '—', foot, symbol);
      return `<button type="button" class="stat-card stat-card-action${activeCard ? ' is-active' : ''}" data-quick-status="${escapeHTML(filterStatus)}">
        <div class="stat-title">${icon(symbol)}<span>${escapeHTML(title)}</span></div>
        <div class="stat-value">${count ?? '—'}</div>
        <div class="stat-foot">${escapeHTML(foot)}</div>
      </button>`;
    }).join('') + '</div>';
  }

  // 用途 展示独立工作台的快捷处置条，聚合进行中、失败及快捷上传入口。
  // 参数 无，读取真实目录状态与上传权限。
  // 返回值 工作台快捷操作与进度提示条 HTML。
  function uploadDashboardStrip() {
    const activeCount = state.uploadCounts ? state.uploadCounts.active
      : state.reports?.filter(item => activeUploadStatuses.includes(item.latestRunStatus || '')).length ?? 0;
    const failedCount = state.uploadCounts ? state.uploadCounts.failed
      : state.reports?.filter(item => item.latestRunStatus === 'FAILED').length ?? 0;
    const parts = [];
    if (activeCount > 0) parts.push(`当前有 ${activeCount} 份报告正在排队或执行审核，页面每 10 秒自动刷新进度`);
    if (failedCount > 0) parts.push(`有 ${failedCount} 份报告最近一次审核失败，可筛选后重试`);
    if (!parts.length) parts.push('点击上方统计卡片可快速按状态筛选，打开审阅可对照 PDF 原件逐条复核');
    const quickActions = [
      failedCount > 0 ? `<button type="button" class="button" data-quick-status="FAILED">查看失败报告（${failedCount}）</button>` : '',
      link('完整报告台账', '#reports'),
    ].filter(Boolean).join('');
    return `<section class="m8-dashboard-strip" aria-label="快捷调度"><p>${escapeHTML(parts.join('；'))}。</p><div class="button-row">${quickActions}</div></section>`;
  }

  // 用途 在报告管理页展示当前生效的筛选条件与一键重置。
  // 参数 无，读取已提交的筛选状态。
  // 返回值 筛选摘要条 HTML，无筛选时为空。
  function activeFilterBar() {
    if (!state.filters.keyword && !state.filters.status) return '';
    const chips = [];
    if (state.filters.keyword) chips.push(`<span>关键词：${escapeHTML(state.filters.keyword)}</span>`);
    if (state.filters.status) chips.push(`<span>状态：${escapeHTML(uploadStates[state.filters.status] || state.filters.status)}</span>`);
    return `<div class="m8-active-filters" role="status"><div class="m8-filter-chips">当前筛选：${chips.join('')}</div><button type="button" class="text-button" data-reset-filter>清空筛选</button></div>`;
  }

  // 用途 在独立工作台首页提供统计概览与最近动态，在报告管理提供完整检索台账。
  // 参数 无，使用当前会话、目录状态及已校验的上传摘要。
  // 返回值 对应职责清晰的独立工作台或报告管理页面 HTML。
  function uploadDirectory() {
    const home = state.route.name === 'dashboard';
    const filtered = Boolean(state.filters.keyword || state.filters.status || state.cursor);
    const hint = canUploadReport(state.actor) ? '上传 PDF 后可在这里发起审核。' : '当前账号没有上传权限。';
    let content = errorBox('reports');
    if (!content && !state.reports) content = empty('正在读取报告', '正在加载独立上传的 PDF…');
    if (!content && !state.reports.length) {
      content = filtered
        ? empty('暂无符合条件的报告', '请调整文件名或审核状态后重试。', '<button type="button" class="button" data-reset-filter>清空筛选</button>')
        : empty('暂无上传报告', hint, uploadEntry());
    }
    const headerActions = home ? `${uploadEntry()}${link('报告管理', '#reports')}` : uploadEntry();
    const listTitle = home ? '最近报告与动态' : '报告台账';
    const listExtra = home
      ? link('进入报告管理', '#reports')
      : `<span class="muted">${state.uploadCounts ? '共 ' + state.uploadCounts.total + ' 份 · ' : ''}${state.reports ? '本页 ' + state.reports.length + ' 份' : ''}</span>`;
    return heading(
      home ? '报告审核工作台' : '报告管理',
      home
        ? uploadScopeLabel(state.actor) + '。查看审核概览、跟进执行进度或上传新报告。'
        : uploadScopeLabel(state.actor) + '。按文件名和审核状态检索台账，查看问题摘要并进入对照审阅。',
      headerActions,
    ) +
      (home ? uploadMetrics() + uploadDashboardStrip() : '') +
      `<section class="panel section-gap" aria-labelledby="report-list-title">
        <div class="panel-heading"><h2 id="report-list-title">${listTitle}</h2>${listExtra}</div>
        ${reportFilters()}${home ? '' : activeFilterBar()}${content || uploadTable(state.reports)}${pager()}</section>`;
  }

  function dashboard() {
    const stats = state.reports ? pageMetrics(state.reports) : null;
    const cards = [ ['当前页报告', stats?.total, '当前查询返回条数', 'file'], ['待初审', stats?.initial, '当前页 · 平台办理', 'scan'], ['待终审', stats?.final, '当前页 · 平台办理', 'user'], ['已通过', stats?.approved, '当前页 · 平台办理', 'shield'] ];
    return heading('报告审核工作台', '从报告材料到问题证据，在同一工作空间查看与追溯。', link('查看报告材料', href('upload'), true)) +
      `<section class="hero m8-hero"><div class="hero-main"><div class="hero-icon">${icon('scan')}</div><div><span class="eyebrow">报告质量审核</span><h2>${readySelection() ? value(state.report.systemName) : '每一条审核意见，都从证据出发'}</h2><p>原平台会话 · 辖区范围读取 · 原文与结果分别留痕</p></div></div><div class="button-row">${uploadEntry() || (!readySelection() ? link('查看报告目录', '#reports') : '')}${readySelection() ? link('进入当前报告', href('execution')) : ''}</div></section>` +
      `<div class="stats-grid">${cards.map(([title, count, text, name]) => metric(title, count ?? '—', text, name)).join('')}</div>` +
      `<div class="content-grid"><section class="panel"><div class="panel-heading"><h2>报告目录</h2>${link('全部报告', '#reports')}</div><p class="m8-panel-note">仅展示当前查询页，不代表全辖区报告总数。</p>${errorBox('reports') || (state.reports ? reportTable(state.reports.slice(0, 5), true) : empty('正在读取报告', '按平台账号范围加载报告目录…'))}</section><div class="side-stack">${panel('工作入口', `<div class="m8-shortcuts">${link('审核执行', href('execution'))}${link('问题与证据', href('issues'))}${link('人工复核', href('review'))}${link('规则与依据', href('rules'))}${link('用户与权限', href('permissions'))}</div>`)}</div></div>`;
  }
  function metadata() {
    const report = state.report;
    const fields = [['报告编号', report.number], ['系统名称', report.systemName], ['运营单位', report.organizationName], ['测评机构', report.assessmentOrg], ['保护等级', levelName(report.level)], ['备案编号', report.filingNumber], ['提交时间', formatDate(report.submittedAt)], ['业务版本', report.version]];
    return `<dl class="m8-metadata">${fields.map(([title, text]) => `<div><dt>${title}</dt><dd>${value(text)}</dd></div>`).join('')}</dl>`;
  }
  // 用途 绘制材料列表及既有的材料信息和鉴权下载动作。
  // 参数 compact 指示列表放在报告详情栏内，采用可换行的行式布局。
  // 返回值 材料列表、真实空状态、加载状态或局部错误。
  function attachments(compact = false) {
    if (state.errors.files) return errorBox('files');
    if (state.files === null) return empty('正在读取报告材料', '核对报告归属及材料访问范围…');
    if (!state.files.length) {
      const canEdit = reportOperations(state.actor, state.report).edit;
      const action = canEdit ? platformLink('前往原平台补充材料', casePath(state.report.id)) : '';
      return empty('尚未登记报告材料', '当前报告的材料目录为空。', action);
    }
    if (compact) return `<ul class="m8-attachment-rows">${state.files.map(file => `<li data-record="${file.id}">
      <span class="m8-attachment-icon">${icon('file')}</span>
      <span class="m8-attachment-title"><strong>${value(file.fileName)}</strong><small>${value(materialNames[file.kind] || file.kind)} · ${formatSize(file.size)}</small></span>
      ${attachmentActions(file)}
    </li>`).join('')}</ul>`;
    return `<div class="table-scroll"><table><thead><tr><th>材料名称</th><th>类别</th><th>大小</th><th>上传时间</th><th>操作</th></tr></thead><tbody>${state.files.map(file => `<tr data-record="${file.id}"><td>${icon('file')} ${value(file.fileName)}</td><td>${value(materialNames[file.kind] || file.kind)}</td><td>${formatSize(file.size)}</td><td>${formatDate(file.uploadedAt)}</td><td>${attachmentActions(file)}</td></tr>`).join('')}</tbody></table></div>`;
  }
  // 用途 在不同材料布局中复用同一信息弹窗和下载入口。
  // 参数 file 为已验证、归属当前报告的材料。
  // 返回值 材料操作区的 HTML。
  function attachmentActions(file) {
    return `<div class="button-row m8-file-actions"><button type="button" class="text-button" data-file="${escapeHTML(file.id)}">材料信息</button><a class="text-button" href="${attachmentDownload(state.report.id, file.id)}">下载</a></div>`;
  }
  function timeline() {
    if (state.errors.events) return errorBox('events');
    if (state.events === null) return empty('正在读取办理记录', '读取原平台已保存的审核留痕…', '', 'history');
    if (!state.events.length) return empty('暂无办理记录', '此报告尚无平台保存的办理事件。', '', 'history');
    return `<ol class="m8-timeline">${state.events.map(event => `<li><div class="m8-timeline-dot"></div><div class="m8-timeline-top"><strong>${value(actionNames[event.action] || event.action)}</strong><time>${formatDate(event.occurredAt)}</time></div><p>${value(event.operator)} · ${value(statusNames[event.fromStatus] || event.fromStatus)} → ${value(statusNames[event.toStatus] || event.toStatus)}</p>${event.comment ? `<blockquote>${escapeHTML(event.comment)}</blockquote>` : ''}</li>`).join('')}</ol>`;
  }
  // 用途 在宽屏详情栏或窄屏独立视图呈现所选报告。
  // 参数 无，报告和页签来自当前页面状态。
  // 返回值 报告详情、局部错误或等待选择提示。
  function reportDetail() {
    if (!selectedID()) return `<section class="panel m8-detail-placeholder">${empty('选择一份报告', '从左侧目录选择报告后，可在此核对材料和办理记录。')}</section>`;
    const back = `<a class="m8-report-back" data-back-to-reports href="#reports"><span aria-hidden="true">←</span> 返回报告列表</a>`;
    return `<section class="panel" id="report-detail" tabindex="-1">${back}${readySelection() ? loadedReportDetail() : selectionPrompt()}</section>`;
  }
  // 用途 组织报告身份、三个已接通的页签和原平台办理入口。
  // 参数 无，调用前已确认当前报告读取成功。
  // 返回值 详情标题、活动页签及关联工作入口。
  function loadedReportDetail() {
    const report = state.report;
    const tab = state.detailTab;
    const organization = tab === 'overview' ? '' : `
      <dl class="m8-metadata m8-detail-identity">
        <div><dt>运营单位</dt><dd>${value(report.organizationName)}</dd></div>
        <div><dt>测评机构</dt><dd>${value(report.assessmentOrg)}</dd></div>
      </dl>`;
    const body = tab === 'overview' ? metadata() : tab === 'materials' ? attachments(true) : timeline();
    return `<div class="m8-detail-heading">
        <div class="m8-detail-title">
          <div><h2 id="report-detail-title" tabindex="-1">${value(report.systemName)}</h2>${statusBadge(report.status)}</div>
          <p>${value(report.number)} · ${value(levelName(report.level))} · 版本 ${value(report.version)}</p>
        </div>
        ${platformReportLink()}
      </div>
      ${organization}
      <div class="tabs" role="tablist" aria-label="报告详情">${reportTabs.map(([id, title]) => {
        const active = tab === id;
        const count = id === 'materials' && state.files ? ` <small>${state.files.length}</small>` : '';
        return `<button type="button" class="tab${active ? ' active' : ''}" id="m8-report-tab-${id}" role="tab"
          aria-selected="${active}" aria-controls="m8-report-tab-panel" tabindex="${active ? 0 : -1}"
          data-detail-tab="${id}">${title}${count}</button>`;
      }).join('')}</div>
      <div class="panel-body m8-tab-content${tab === 'materials' ? ' m8-material-tab' : ''}" id="m8-report-tab-panel"
        role="tabpanel" tabindex="0" aria-labelledby="m8-report-tab-${tab}">${body}</div>
      <div class="m8-detail-actions">
        ${evidenceEntry(report.id)}
        <a class="text-button" href="${href('execution')}">查看审核执行</a>
        <a class="text-button" href="${href('results')}">结果总览</a><a class="text-button" href="${href('review')}">人工复核</a>
      </div>`;
  }
  // 用途 在报告管理中并列显示目录和详情，窄屏按已选状态切换视图。
  // 参数 无，筛选、当前页和所选报告均使用已加载的页面状态。
  // 返回值 报告管理页的 HTML。
  function reports() {
    const list = errorBox('reports') || (state.reports ? reportRows(state.reports) : empty('正在读取报告', '按平台权限读取当前页…'));
    return heading('报告管理', '筛选测评报告，核对材料及办理记录') +
      `<div class="m8-report-grid${selectedID() ? ' has-selection' : ''}">
        <section class="panel" id="report-list" aria-labelledby="report-list-title">
          <div class="panel-heading">
            <h2 id="report-list-title" tabindex="-1">测评报告</h2>
            <span class="muted">${state.reports ? '本页 ' + state.reports.length + ' 份' : ''}</span>
          </div>
          ${reportFilters()}${list}${pager()}
        </section>
        ${reportDetail()}
      </div>`;
  }
  // 用途 根据目录来源展示文件名与审核状态，或平台关键词与办理状态。
  // 参数 无，输入值取自当前页面筛选状态。
  // 返回值 按当前账号能访问的报告状态生成筛选表单 HTML。
  function reportFilters() {
    const statuses = independent ? uploadFilters : Object.entries(statusNames)
      .filter(([status]) => status !== 'withdrawn' && (status !== 'draft' || state.actor?.dataScope === 'ALL'));
    const options = statuses.map(([key, title]) => `<option value="${key}" ${key === state.filters.status ? 'selected' : ''}>${title}</option>`).join('');
    return `<form id="platform-filter" class="m8-report-filter">
      <input id="report-keyword" name="keyword" type="search" maxlength="120" placeholder="${independent ? '报告文件名' : '系统、编号或机构'}" aria-label="报告关键词" value="${escapeHTML(state.filters.keyword)}">
      <select id="report-status" name="status" aria-label="${independent ? '审核状态' : '办理状态'}"><option value="">全部状态</option>${options}</select>
      <button type="submit" class="button primary">查询</button><button type="button" class="button" data-reset-filter>重置</button>
    </form>`;
  }
  // 用途 按平台会话和报告当前状态展示材料与维护入口。
  // 参数 无，材料和报告均来自原平台接口。
  // 返回值 当前报告接入页的 HTML。
  function upload() {
    const canEdit = reportOperations(state.actor, state.report).edit;
    const maintain = canEdit ? platformLink('补充或维护材料', casePath(state.report.id)) : '';
    const subtitle = canUploadReport(state.actor)
      ? '上传一份 PDF 原件，上传后直接进入智能审阅。'
      : '查看当前权限范围内已登记的报告材料。';
    return heading(independent ? '报告材料' : '报告接入', subtitle, uploadEntry()) +
      (readySelection() ? selectedCard() + panel('已登记的报告材料', attachments(), maintain) + `<div class="section-gap">${panel('接入信息', metadata())}</div>` : panel('已登记报告', selectionPrompt()));
  }
  // 用途 统一四个审核页面的标题、报告信息和未选择状态。
  // 参数 title 和 subtitle 为页标题和说明，body 为工作区渲染函数，actions 为标题操作区。
  // 返回值 当前页面的完整 HTML。
  function workflowPage(title, subtitle, body, actions = '') {
    const content = readySelection()
      ? selectedCard('upload') + body()
      : panel('所选报告', selectionPrompt());
    return `<div class="m8-workflow">${heading(title, subtitle, actions)}${content}</div>`;
  }
  // 用途 在审核任务和复核页展示已登记材料的读取状态。
  // 参数 无，读取当前报告的材料和请求错误。
  // 返回值 材料计数或对应的加载及失败提示。
  function workflowMaterialCount() {
    if (state.errors.files) return '读取失败';
    if (state.files === null) return '正在读取';
    return state.files.length + ' 份';
  }
  // 用途 将一组办理或审核字段渲染成紧凑摘要。
  // 参数 facts 为标签和已安全生成的字段值数组。
  // 返回值 可换行的定义列表 HTML。
  function workflowFacts(facts) {
    return `<dl class="m8-workflow-facts">${facts.map(([label, content]) =>
      `<div><dt>${escapeHTML(label)}</dt><dd>${content}</dd></div>`
    ).join('')}</dl>`;
  }
  // 用途 渲染结果或问题分类页签，并关联当前内容面板。
  // 参数 type 为页签组，label 为可访问名称，tabs 为分类，content 为当前页签内容。
  // 返回值 可使用键盘切换的页签和内容 HTML。
  function workflowTabs(type, label, tabs, content) {
    const current = state[type + 'Tab'];
    const panelID = 'm8-' + type + '-panel';
    const buttons = tabs.map(([id, title]) => {
      const active = current === id;
      return `<button type="button" class="tab${active ? ' active' : ''}"
        id="m8-${type}-tab-${id}" data-${type}-tab="${id}" role="tab"
        aria-selected="${active}" aria-controls="${panelID}"
        tabindex="${active ? 0 : -1}">${title}</button>`;
    }).join('');
    return `<div class="tabs" role="tablist" aria-label="${label}">${buttons}</div>
      <div class="panel-body m8-tab-content" role="tabpanel" id="${panelID}"
        aria-labelledby="m8-${type}-tab-${current}" tabindex="0">${content}</div>`;
  }
  // 用途 从审核执行导航进入所选报告的正式审核页面。
  // 参数 无，报告上下文来自当前导航。
  // 返回值 报告选择提示或正式审核入口。
  function execution() {
    return workflowPage('审核执行', '选择报告后可查看原件和审核任务。', () =>
      panel('审核任务', evidenceEntry(selectedID())));
  }
  // 用途 分别展示机器审核结果和平台办理结果。
  // 参数 无，读取当前报告、页签和办理记录。
  // 返回值 结果总览工作区 HTML。
  function results() {
    return workflowPage('结果总览', '查看 AI 审核结果与平台办理记录。', () => {
      const ai = link('查看问题与原件', href('issues'), true);
      const platform = workflowFacts([
        ['平台办理状态', statusBadge(state.report.status)],
        ['报告版本', value(state.report.version)],
      ]) + `<h3 class="m8-workflow-subheading">办理记录</h3>${timeline()}`;
      const tabs = workflowTabs('result', '结果类型', [
        ['ai', 'AI 审核结果'], ['platform', '平台办理结果'],
      ], state.resultTab === 'ai' ? ai : platform);
      return `<section class="panel">${tabs}</section>`;
    });
  }
  // 用途 从「问题与证据」进入所选报告的智能对照审阅页。
  // 参数 无，报告上下文来自当前导航。
  // 返回值 报告选择提示或正式审阅入口。
  function issues() {
    return workflowPage('问题与证据', '选择报告后可对照原件和审核发现。', () =>
      panel('问题与证据', evidenceEntry(selectedID())));
  }
  // 用途 展示报告的人工办理入口、已保存意见和机器发现状态。
  // 参数 无，读取当前报告、材料和办理记录。
  // 返回值 人工复核工作区 HTML。
  function review() {
    const subtitle = independent ? '核对办理记录，在问题与证据中逐条复核。' : '核对已有意见，从等保平台进入正式办理。';
    return workflowPage('人工复核', subtitle, () => {
      const report = state.report;
      const handling = workflowFacts([
        ['当前办理状态', statusBadge(report.status)], ['业务版本', value(report.version)],
        ['已登记材料', workflowMaterialCount()],
      ]) + errorBox('files') + platformReportLink();
      return `<div class="m8-workflow-grid">
        <div class="m8-workflow-stack">
          ${panel('平台办理信息', handling)}
          ${panel('已保存的办理记录', timeline())}
        </div>
        ${panel('机器发现复核', link('查看问题与证据', href('issues')))}
      </div>`;
    });
  }
  // 用途 展示当前报告操作记录，合并部署时按权限提供系统审计入口。
  // 参数 无，使用已加载的报告及会话。
  // 返回值 办理记录页 HTML。
  function history() {
    const audit = state.actor?.pages?.includes('/audit') ? platformLink('平台系统审计', '/audit') : '';
    return heading('操作记录', '查看当前报告在原平台保存的办理留痕；不将页面点击当作持久化审计。', audit) + selectedCard() + panel('报告办理记录', readySelection() ? timeline() : selectionPrompt());
  }
  // 用途 展示按平台会话授权读取的知识条目。
  // 参数 无，数据来自主系统知识库接口。
  // 返回值 当前账号可访问的知识内容或权限提示。
  function rules() {
    if (!state.actor.pages.includes('/knowledge')) {
      return heading('规则与依据', '当前平台账号没有知识库访问权限。');
    }
    const items = state.knowledge;
    const entry = state.entry;
    return heading('规则与依据', '检索平台现有知识库，核对条目来源；知识条目不自动成为执行规则。', state.actor?.pages?.includes('/knowledge') ? platformLink('原平台知识库', '/knowledge') : '') +
      note('机器规则包及其版本尚未获取。下方仅展示平台已启用知识条目，不推断标准正文授权或规则绑定状态。') +
      `<section class="panel"><div class="panel-heading"><h2>平台知识库</h2><span class="muted">${items ? '本页 ' + items.length + ' 条' : '正在读取'}</span></div><form id="knowledge-filter" class="toolbar m8-filter"><label>关键词<input id="knowledge-keyword" name="keyword" type="search" maxlength="120" value="${escapeHTML(state.kbFilters.keyword)}" placeholder="标题或正文关键词"></label><label>分类<select id="knowledge-category" name="category"><option value="">全部分类</option>${Object.entries(categories).map(([key, title]) => `<option value="${key}" ${state.kbFilters.category === key ? 'selected' : ''}>${title}</option>`).join('')}</select></label><button class="button primary" type="submit">检索</button><button type="button" class="button" data-reset-knowledge>重置</button></form>${errorBox('knowledge') || (items === null ? empty('正在读取知识条目', '按平台现有权限检索知识库…', '', 'book') : items.length ? `<div class="table-scroll"><table><thead><tr><th>条目标题</th><th>分类</th><th>来源</th><th>更新时间</th><th>操作</th></tr></thead><tbody>${items.map(item => `<tr data-record="${escapeHTML(item.id)}"><td><strong>${value(item.title)}</strong><small>${(item.tags || []).map(escapeHTML).join(' · ')}</small></td><td>${value(categories[item.category] || item.category)}</td><td>${value(item.source)}</td><td>${formatDate(item.updatedAt)}</td><td><button type="button" class="text-button" data-knowledge="${escapeHTML(item.id)}">查看正文</button></td></tr>`).join('')}</tbody></table></div>` : empty('暂无符合条件的知识条目', '可调整关键词与分类后重试。', '', 'book'))}${pager(true)}</section>` +
      (state.entryID ? `<div class="section-gap">${panel(entry ? entry.title : '知识条目', errorBox('entry') || (entry ? `<dl class="m8-metadata"><div><dt>来源</dt><dd>${value(entry.source)}</dd></div><div><dt>版本</dt><dd>${value(entry.version)}</dd></div></dl><pre class="m8-plain-text">${escapeHTML(entry.body)}</pre>${platformLink('在原平台查看', knowledgePath(entry.id))}` : empty('正在读取条目正文', '核对条目身份与当前访问权限…', '', 'book')), '<button class="text-button" type="button" data-close-entry>收起</button>')}</div>` : '');
  }
  // 用途 区分独立上传与正式报告范围，展示当前会话授予的审核权限。
  // 参数 无，使用已验证的平台会话。
  // 返回值 权限页 HTML。
  function permissions() {
    const actor = state.actor;
    const permissions = independent
      ? actor.permissions.filter(code => [reportAuditPermission, caseEditPermission, 'admin.ai-review.view'].includes(code))
      : actor.permissions;
    const area = independent ? uploadScopeLabel(actor)
      : actor.dataScope === 'AREA' ? '监管辖区 ' + actor.areaCode + ' · 已提交报告' : '全域报告与草稿';
    return heading('用户与权限', '查看当前账号的审核权限和报告范围。') +
      `<div class="two-column">${panel('当前登录身份', `<dl class="m8-definition"><div><dt>用户</dt><dd>${value(actor.name)}</dd></div><div><dt>平台角色</dt><dd>${value(roleLabels[actor.roleCode] || '平台账号')}</dd></div><div><dt>数据范围</dt><dd>${escapeHTML(area)}</dd></div><div><dt>登录来源</dt><dd>监管平台原会话</dd></div></dl>${platformLink('返回原平台', actor.home === '/filings' ? '/filings' : '/')}`)}${panel('访问边界', `<ul class="m8-boundaries"><li>${independent ? '原件和审核记录按上传时的辖区共享，未分配辖区的报告仅系统管理员可见。' : '报告、材料与办理记录由服务端按现有范围校验。'}</li><li>当前报告可见范围：${escapeHTML(area)}。</li><li>首次改密、会话过期及账号停用沿用原平台规则。</li></ul>`)}</div><div class="section-gap">${panel('会话已授予的功能标识', permissions.length ? `<div class="m8-permission-tags">${permissions.map(item => `<code>${escapeHTML(item)}</code>`).join('')}</div><p class="muted section-gap">功能标识用于解释当前平台会话，实际操作仍由服务端及具体报告状态决定。</p>` : empty('未返回功能标识', '请刷新重新验证当前平台会话。', '', 'shield'))}</div>`;
  }
  const screens = independent
    ? { dashboard: uploadDirectory, reports: uploadDirectory, rules, permissions }
    : { dashboard, reports, upload, execution, results, issues, review, rules, history, permissions };
  // 后台只同步有差异的节点。目录按记录 ID 对齐，插入新行时保留原行及焦点。
  function patchChildren(parent, fragment) {
    let current = parent.firstChild;
    for (const next of [...fragment.childNodes]) {
      const key = next.dataset?.record;
      if (key && current?.dataset?.record !== key) {
        const row = [...parent.children].find(child => child.dataset.record === key);
        if (row && parent.moveBefore) parent.moveBefore(row, current);
        else parent.insertBefore(row || next, current);
        if (!row) continue;
        current = row;
      }
      if (!current) {
        parent.append(next);
        continue;
      }
      const following = current.nextSibling;
      if (current.nodeName !== next.nodeName || current.id !== next.id) {
        current.replaceWith(next);
      } else if (!current.isEqualNode(next)) {
        if (current.nodeType === Node.TEXT_NODE) {
          current.data = next.data;
        } else {
          for (const name of current.getAttributeNames()) {
            if (!next.hasAttribute(name)) current.removeAttribute(name);
          }
          for (const { name, value } of next.attributes) {
            if (current.getAttribute(name) !== value) current.setAttribute(name, value);
          }
          patchChildren(current, next);
        }
      }
      current = following;
    }
    while (current) {
      const following = current.nextSibling;
      current.remove();
      current = following;
    }
  }

  let unmountAnnotation;
  // showAnnotation 保留审核导航、鉴权与水印，异步加载结束时检查当前页面是否仍有效。
  async function showAnnotation() {
    const content = el('content');
    if (!canAnnotate(state.actor)) {
      content.innerHTML = empty('无标注权限', '请使用具备数据中心权限的系统管理员账号。', link('返回工作台', '#dashboard'));
      return;
    }
    const host = document.createElement('div');
    host.textContent = '正在打开标注工作台…';
    content.replaceChildren(host);
    try {
      const { mountAnnotation } = await import('/src/features/dataset/mount.ts');
      if (!host.isConnected) return;
      const dispose = await mountAnnotation(host);
      if (host.isConnected) unmountAnnotation = dispose;
      else dispose?.();
    } catch {
      if (host.isConnected) host.innerHTML = empty('标注工作台加载失败', '请刷新重试。', '<button class="button" data-refresh>重试</button>');
    }
  }
  function updateContent() {
    if (state.route.name === 'annotation') return;
    const template = document.createElement('template');
    template.innerHTML = screens[state.route.name]();
    patchChildren(el('content'), template.content);
  }

  // 用途 重新渲染当前页，并在更新 DOM 后恢复目录滚动和可用控件的焦点。
  // 参数 无，当前路由和读取状态来自页面状态。
  // 返回值 无。
  function render() {
    unmountAnnotation?.();
    unmountAnnotation = undefined;
    const route = state.route;
    const focus = document.activeElement?.id;
    const selection = document.activeElement?.selectionStart;
    const oldList = el('report-list-scroll');
    if (oldList?.clientHeight) reportListScroll = oldList.scrollTop;
    for (const [id, names] of navigationGroups) {
      const items = names.map(name => navigation.find(item => item[0] === name));
      el(id).innerHTML = items.map(([name, title, symbol]) => `<a class="nav-item ${route.name === name ? 'active' : ''}" href="${href(name)}" title="${title}" ${route.name === name ? 'aria-current="page"' : ''}>${icon(symbol)}<span class="nav-text">${title}</span></a>`).join('');
    }
    if (independent && canUploadReport(state.actor)) {
      el('main-nav').insertAdjacentHTML('beforeend',
        `<a class="nav-item" href="${reviewUploadPath}" title="上传与记录">${icon('upload')}<span class="nav-text">上传与记录</span></a>`);
    }
    if (canAnnotate(state.actor)) {
      const current = route.name === 'annotation';
      el(independent ? 'main-nav' : 'ai-nav').insertAdjacentHTML('beforeend', `<a class="nav-item ${current ? 'active' : ''}" href="#annotation" title="标注工作台" ${current ? 'aria-current="page"' : ''}>${icon('annotation')}<span class="nav-text">标注工作台</span></a>`);
    }
    const filingPath = filingWorkbenchPath(state.actor);
    if (filingPath) {
      el('main-nav').insertAdjacentHTML('beforeend', `<a class="nav-item" href="${filingPath}" title="备案材料审阅">${icon('file')}<span class="nav-text">备案材料审阅</span></a>`);
    }
    el('crumb').textContent = route.name === 'annotation' ? '标注工作台' : navigation.find(item => item[0] === route.name)?.[1] || '工作台';
    el('content').setAttribute('aria-busy', String(state.loading));
    if (!state.actor) {
      el('content').innerHTML = empty(state.loading ? '正在进入审核工作空间' : '暂不可访问审核工作空间', state.loading ? '校验平台账号与报告范围…' : '请刷新重试，或返回原平台核对账号权限。', state.loading ? '' : '<button type="button" class="button" data-refresh>重新校验</button>', 'shield');
      return;
    }
    if (route.name === 'annotation') {
      if (state.loading) el('content').textContent = '正在校验标注权限…';
      else void showAnnotation();
      return;
    }
    el('content').innerHTML = screens[route.name]();
    if (route.name === 'reports') restoreReportView();
    if (focus && ['report-keyword', 'report-status', 'knowledge-keyword', 'knowledge-category'].includes(focus)) {
      const field = el(focus);
      field?.focus({ preventScroll: true });
      if (selection !== null && field?.type === 'search') field.setSelectionRange(selection, selection);
    }
  }
  // 用途 保持桌面目录滚动，并在窄屏返回时恢复可见位置。
  // 参数 无，使用进入详情前记录的目录位置和待聚焦视图。
  // 返回值 无。
  function restoreReportView() {
    const list = el('report-list-scroll');
    if (list?.clientHeight) list.scrollTop = reportListScroll;
    if (state.loading || !reportFocus) return;
    if (reportFocus.detail) {
      (el('report-detail-title') || el('report-detail'))?.focus({ preventScroll: true });
    } else {
      const previousRow = el('m8-report-link-' + reportFocus.previousID);
      (previousRow || el('report-list-title'))?.focus({ preventScroll: true });
      if (compactReports.matches) window.scrollTo({ top: compactListScroll, behavior: 'instant' });
    }
    reportFocus = null;
  }
  // 用途 在查询条件或目录页变更后回到新列表起点。
  // 参数 无，已有详情和筛选状态由对应操作维护。
  // 返回值 无。
  function resetReportListPosition() {
    reportListScroll = compactListScroll = 0;
    const list = el('report-list-scroll');
    if (list) list.scrollTop = 0;
    if (state.route.name === 'reports' && !selectedID() && compactReports.matches) window.scrollTo({ top: 0 });
  }
  function showFile(file) {
    el('m8-dialog').dataset.file = file.id;
    el('m8-dialog-title').textContent = file.fileName;
    el('m8-dialog-content').innerHTML = `<dl class="m8-definition"><div><dt>材料类别</dt><dd>${value(materialNames[file.kind] || file.kind)}</dd></div><div><dt>文件大小</dt><dd>${formatSize(file.size)}</dd></div><div><dt>上传时间</dt><dd>${formatDate(file.uploadedAt)}</dd></div></dl><div class="section-gap">${link('鉴权下载材料', (document.body.dataset.reviewReadApi || '/api/v1') + attachmentPath(state.report.id, file.id), true)}</div>`;
  }
  function clearDialog() {
    delete el('m8-dialog').dataset.file;
    if (el('m8-dialog').open) el('m8-dialog').close();
    el('m8-dialog-content').replaceChildren();
    el('m8-dialog-title').textContent = '材料信息';
  }
  function clearData() {
    state.reports = state.uploadCounts = state.report = state.files = state.events = state.knowledge = state.entry = null;
    state.next = state.kbNext = '';
    clearDialog();
  }
  // 用途 清除失效的会话及该账号的屏幕水印。
  // 参数 error 为登录或鉴权异常。
  // 返回值 无，沿用登录跳转逻辑。
  function fatal(error) {
    watermark.destroy();
    generation++;
    controller?.abort();
    clearData();
    state.actor = null;
    state.loading = false;
    el('session-name').textContent = '平台身份未验证';
    el('session-avatar').textContent = '·';
    el('workspace-scope').textContent = '暂不可访问报告';
    el('session-state').textContent = '未验证';
    el('platform-error').textContent = error.message;
    el('platform-error').hidden = false;
    render();
    const returnTo = '?redirect=' + encodeURIComponent('/review/' + location.hash);
    if (error.status === 401) {
      const city = loginCityCode === undefined ? '' : '&reviewCity=' + encodeURIComponent(loginCityCode);
      location.replace('/login' + returnTo + city);
    } else if (error.code === 'password_change_required') {
      location.replace('/account/password' + returnTo);
    }
  }
  function temporaryFailure(error) {
    return error.code !== 'password_change_required' && (error.cause instanceof TypeError || error.status >= 500);
  }

  // 用途 更新审核工作台的登录入口、当前身份与显示范围。
  // 参数 actor 为通过会话校验的账号。
  // 返回值 无。
  function showSession(actor) {
    loginCityCode = actor.cityCode ?? '';
    state.actor = actor;
    watermark.update(actor);
    if (actor.dataScope === 'AREA' && state.filters.status === 'draft') {
      state.filters.status = '';
      state.cursor = '';
      state.previous = [];
    }
    const home = actor.home === '/filings' ? '/filings' : '/';
    el('session-name').textContent = actor.name || '平台用户';
    el('session-avatar').textContent = [...(actor.name || '审')][0];
    el('workspace-scope').textContent = independent ? uploadScopeLabel(actor)
      : actor.dataScope === 'AREA' ? '辖区 ' + (actor.areaCode || '未指定') : '平台授权全域';
    el('platform-home').href = home;
    el('return-platform').href = independent ? '#permissions' : home;
    if (independent) el('return-platform').setAttribute('aria-label', '查看审核权限');
    el('session-state').textContent = roleLabels[actor.roleCode] || '平台账号';
  }

  // 自动校验和手动刷新复用同一次读取。只有首次进入、切换查询或身份变化时重建页面。
  async function refresh({ reset = false, silent = false, manual = false } = {}) {
    clearTimeout(resumeTimer);
    clearTimeout(activeTimer);
    if (silent && controller) return;
    if (reset) { state.cursor = ''; state.previous = []; resetReportListPosition(); }
    const own = ++generation;
    controller?.abort();
    controller = new AbortController();
    const signal = controller.signal;
    const refreshButton = manual ? el('refresh-platform') : null;
    if (refreshButton) {
      refreshButton.disabled = true;
      refreshButton.textContent = '刷新中…';
    }
    silent = silent && Boolean(state.actor);
    if (!silent) {
      clearData();
      state.actor = null;
      state.errors = {};
      state.loading = true;
      el('platform-error').hidden = true;
      el('session-state').textContent = '校验中';
      render();
    }
    try {
      const actor = readActor(await request('/ai-review/context', signal));
      if (own !== generation) return;
      if (silent && JSON.stringify(actor) !== JSON.stringify(state.actor)) {
        // 会话、辖区或权限变化时立即移除上个身份的数据，不能等目录请求完成。
        silent = false;
        clearData();
        state.errors = {};
        state.loading = true;
      }
      if (!silent) {
        showSession(actor);
        render();
      }
      el('checked-at').textContent = '会话校验 ' + new Date().toLocaleTimeString('zh-CN', { hour12: false });

      // 并行请求先写入本轮快照，防止切换页签时显示尚未收齐的结果。
      const pending = { errors: {} };
      let stale = false;
      const entryID = state.entryID;
      const read = async (key, query, apply) => {
        try {
          const result = key === 'reports' ? await requestReports(query, signal) : await request(query, signal);
          if (own !== generation) return;
          apply(result);
        } catch (error) {
          if (own !== generation || error.name === 'AbortError') return;
          if (error.status === 401 || error.status === 403 || error.code === 'password_change_required') {
            fatal(error);
            return;
          }
          if (silent && state[key] !== null && temporaryFailure(error)) {
            stale = true;
            return;
          }
          pending[key] = null;
          if (key === 'reports') { pending.next = ''; pending.uploadCounts = null; }
          if (key === 'knowledge') pending.kbNext = '';
          pending.errors[key] = error.status === 404 ? '所选资源不存在或当前账号无权读取，请重新选择。' : error.message;
        }
      };
      const tasks = [];
      const pageName = state.route.name;
      if (pageName === 'dashboard' || pageName === 'reports') {
        const filters = { ...state.filters, cursor: state.cursor };
        tasks.push(read('reports', filters, result => {
          const page = independent ? readUploadPage(result) : readPage(result);
          pending.reports = independent ? page.items : page.items.map(item => readReport(item));
          pending.uploadCounts = independent ? (page.counts || null) : null;
          pending.next = page.nextCursor || '';
        }));
      }
      if (!independent && selectedID() && !['rules', 'permissions'].includes(pageName)) {
        const id = selectedID();
        tasks.push(read('report', casePath(id), result => { pending.report = readReport(result, id); }));
        if (['reports', 'upload', 'review'].includes(pageName)) {
          tasks.push(read('files', casePath(id) + '/attachments', result => { pending.files = readAttachments(result); }));
        }
        if (['reports', 'results', 'review', 'history'].includes(pageName)) {
          tasks.push(read('events', casePath(id) + '/review-history', result => { pending.events = readHistory(result); }));
        }
      }
      if (pageName === 'rules' && actor.pages.includes('/knowledge')) {
        tasks.push(read('knowledge', knowledgeQuery({ ...state.kbFilters, cursor: state.kbCursor }), result => {
          const page = readPage(result);
          for (const item of page.items) { knowledgePath(item?.id); if (typeof item.title !== 'string' || (item.tags !== undefined && (!Array.isArray(item.tags) || item.tags.some(tag => typeof tag !== 'string')))) throw new Error('平台返回了无效知识条目'); }
          pending.knowledge = page.items;
          pending.kbNext = page.nextCursor || '';
        }));
        if (entryID) tasks.push(read('entry', knowledgePath(entryID), result => {
          if (result.id !== entryID || typeof result.body !== 'string') throw new Error('平台返回了无效知识正文');
          pending.entry = result;
        }));
      }
      await Promise.all(tasks);
      if (own !== generation) return;
      if (entryID !== state.entryID) {
        delete pending.entry;
        delete pending.errors.entry;
      }
      if (stale) el('checked-at').textContent = '部分数据更新失败，保留上次结果';
      state.loading = false;
      const unchanged = key => JSON.stringify(pending[key]) === JSON.stringify(state[key]);
      if (silent && Object.keys(pending).every(unchanged)) {
        scheduleActivePoll();
        return;
      }
      const fileID = el('m8-dialog').dataset.file;
      const previousFile = fileID && state.files?.find(file => file.id === fileID);
      Object.assign(state, pending);
      if (fileID) {
        const file = state.files?.find(item => item.id === fileID);
        if (!file || !state.report) clearDialog();
        else if (JSON.stringify(file) !== JSON.stringify(previousFile)) showFile(file);
      }
      if (silent) updateContent();
      else render();
      scheduleActivePoll();
    } catch (error) {
      if (own !== generation || error.name === 'AbortError') return;
      if (silent && temporaryFailure(error)) {
        el('checked-at').textContent = '更新失败，保留上次结果';
      } else fatal(error);
    } finally {
      if (refreshButton) {
        refreshButton.disabled = false;
        refreshButton.textContent = '刷新';
      }
      if (controller?.signal === signal) controller = undefined;
    }
  }
  function closeNavigation() {
    el('m8-sidebar').classList.remove('open');
    el('menu-toggle').setAttribute('aria-expanded', 'false');
    el('nav-scrim').hidden = true;
    const sidebar = el('m8-sidebar');
    const inside = sidebar.contains(document.activeElement);
    el('content').closest('.main-shell').inert = false;
    sidebar.inert = compactNavigation.matches;
    if (inside && compactNavigation.matches) el('menu-toggle').focus();
  }
  compactNavigation.addEventListener('change', closeNavigation);
  // 用途 按片段导航，独立部署时从地址栏清除旧的正式报告标识。
  // 参数 无，读取浏览器 hash 和当前可见视图。
  // 返回值 无。
  function navigate() {
    closeNavigation();
    const previous = state.route;
    try { state.route = parseRoute(location.hash); }
    catch (error) { state.route = { name: 'reports', reportID: '' }; fatal(error); return; }
    if (independent && state.route.name === 'reports' && location.hash !== '#reports') {
      window.history.replaceState(null, '', '#reports');
    }
    if (state.route.reportID && ['issues', 'execution'].includes(state.route.name)) {
      location.replace(casePath(state.route.reportID) + '/ai-review');
      return;
    }
    const fromList = previous.name === 'reports' && !previous.reportID;
    const fromDetail = previous.name === 'reports' && Boolean(previous.reportID);
    const inReports = state.route.name === 'reports';
    if (fromList && inReports && selectedID() && compactReports.matches) compactListScroll = window.scrollY;
    reportFocus = null;
    if (inReports && selectedID()) reportFocus = { detail: true };
    if (inReports && !selectedID() && fromDetail) reportFocus = { previousID: previous.reportID };
    state.detailTab = 'overview';
    state.entryID = '';
    refresh();
    el('content').focus({ preventScroll: true });
    if (!inReports || !fromList || compactReports.matches) window.scrollTo({ top: 0, behavior: 'instant' });
  }
  // 用途 切换报告详情页签并聚焦当前按钮。
  // 参数 tab 为当前详情支持的页签编码。
  // 返回值 无。
  function selectReportTab(tab) {
    state.detailTab = tab;
    updateContent();
    el('m8-report-tab-' + tab)?.focus({ preventScroll: true });
  }
  // 用途 切换审核工作区的页签并聚焦当前按钮。
  // 参数 type 为页签组，tab 为该组中的分类编码。
  // 返回值 无。
  function selectWorkflowTab(type, tab) {
    state[type + 'Tab'] = tab;
    updateContent();
    el('m8-' + type + '-tab-' + tab)?.focus({ preventScroll: true });
  }
  // 用途 通过左右方向键及首尾键切换工作台页签。
  // 参数 event 为触发按键的键盘事件。
  // 返回值 无，其他区域的按键沿用浏览器行为。
  function handleTabKey(event) {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
    const tab = event.target.closest?.('[data-detail-tab], [data-result-tab]');
    if (!tab) return;
    const tabs = Array.from(tab.closest('[role="tablist"]').querySelectorAll('[role="tab"]'));
    const current = tabs.indexOf(tab);
    const next = {
      ArrowLeft: (current + tabs.length - 1) % tabs.length,
      ArrowRight: (current + 1) % tabs.length,
      Home: 0,
      End: tabs.length - 1,
    };
    event.preventDefault();
    tabs[next[event.key]].click();
  }
  // 未提交的输入只留在表单中，后台更新始终使用上次提交的查询条件。
  document.addEventListener('submit', event => {
    if (event.target.id !== 'platform-filter' && event.target.id !== 'knowledge-filter') return;
    event.preventDefault();
    const form = new FormData(event.target);
    if (event.target.id === 'platform-filter') { state.filters = { keyword: String(form.get('keyword') || '').trim(), status: String(form.get('status') || '') }; refresh({ reset: true }); }
    else { state.kbFilters = { keyword: String(form.get('keyword') || '').trim(), category: String(form.get('category') || '') }; state.kbCursor = ''; state.kbPrevious = []; state.entryID = ''; refresh(); }
  });
  document.addEventListener('click', event => {
    if (event.target.closest('.m8-skip')) { event.preventDefault(); el('content').focus(); return; }
    const button = event.target.closest('button');
    if (event.target.closest('.sidebar a')) closeNavigation();
    if (!button) return;
    if (button.hasAttribute('data-refresh') || button.id === 'refresh-platform') refresh({ silent: state.route.name !== 'annotation', manual: button.id === 'refresh-platform' });
    else if (button.hasAttribute('data-quick-status')) {
      const targetStatus = button.dataset.quickStatus || '';
      state.filters = { ...state.filters, status: targetStatus };
      state.cursor = '';
      state.previous = [];
      resetReportListPosition();
      if (state.route.name !== 'reports') location.hash = routeHref('reports');
      else refresh({ reset: true });
    }
    else if (button.id === 'menu-toggle') {
      if (!compactNavigation.matches) { applyRail(!shell.classList.contains('rail')); return; }
      const open = el('m8-sidebar').classList.toggle('open');
      el('menu-toggle').setAttribute('aria-expanded', String(open));
      el('nav-scrim').hidden = !open;
      el('m8-sidebar').inert = compactNavigation.matches && !open;
      el('content').closest('.main-shell').inert = compactNavigation.matches && open;
      if (open) el('m8-sidebar').querySelector('[aria-current="page"]')?.focus();
    } else if (button.id === 'nav-scrim') closeNavigation();
    else if (button.hasAttribute('data-clear-selection')) location.hash = routeHref('reports');
    else if (button.hasAttribute('data-reset-filter')) { state.filters = { keyword: '', status: '' }; refresh({ reset: true }); }
    else if (button.hasAttribute('data-reset-knowledge')) { state.kbFilters = { keyword: '', category: '' }; state.kbCursor = ''; state.kbPrevious = []; state.entryID = ''; refresh(); }
    else if (button.dataset.detailTab) selectReportTab(button.dataset.detailTab);
    else if (button.dataset.resultTab) selectWorkflowTab('result', button.dataset.resultTab);
    else if (button.dataset.page) {
      const kb = button.dataset.collection === 'knowledge';
      const previous = kb ? state.kbPrevious : state.previous;
      const cursor = kb ? 'kbCursor' : 'cursor';
      const next = kb ? state.kbNext : state.next;
      if (state.loading) return;
      if (button.dataset.page === 'next' && next) { previous.push(state[cursor]); state[cursor] = next; }
      else if (button.dataset.page === 'previous' && previous.length) state[cursor] = previous.pop();
      else return;
      if (!kb) resetReportListPosition();
      refresh();
    } else if (button.dataset.knowledge) { state.entryID = button.dataset.knowledge; refresh(); }
    else if (button.hasAttribute('data-close-entry')) { state.entryID = ''; state.entry = null; updateContent(); }
    else if (button.dataset.file && state.files && state.report) {
      const file = state.files.find(item => item.id === button.dataset.file);
      if (!file) return;
      showFile(file);
      el('m8-dialog').showModal();
    } else if (button.id === 'close-dialog') el('m8-dialog').close();
  });
  document.addEventListener('keydown', event => {
    if (event.key === 'Escape') closeNavigation();
    handleTabKey(event);
  });
  window.addEventListener('hashchange', navigate);
  function refreshVisible() {
    if (active && !document.hidden) return refresh({ silent: true });
  }
  function resume() {
    clearTimeout(resumeTimer);
    if (document.hidden) {
      clearTimeout(activeTimer);
      return;
    }
    if (active && !controller) resumeTimer = setTimeout(refreshVisible, 150);
  }
  window.addEventListener('focus', resume);
  document.addEventListener('visibilitychange', resume);
  window.addEventListener('storage', event => {
    if (event.key === 'grade-business.auth-change') refresh();
  });
  const start = () => {
    active = true;
    clearInterval(timer);
    timer = setInterval(refreshVisible, 60000);
  };
  window.addEventListener('pagehide', () => {
    active = false;
    clearTimeout(resumeTimer);
    clearTimeout(activeTimer);
    generation++;
    controller?.abort();
    clearInterval(timer);
    clearData();
    state.actor = null;
    watermark.destroy();
    state.loading = false;
    render();
  });
  window.addEventListener('pageshow', event => { if (event.persisted) { start(); navigate(); } });
  applyRail();
  start();
  navigate();
}
