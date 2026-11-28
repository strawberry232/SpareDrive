'use strict';

const $ = id => document.getElementById(id);
const state = { admin: false, public: false, parts: [], dir: '', query: '', entries: [], nonce: 0, busy: false };
const selection = new Map();
const selectionLimit = 200;
let visibleItems = [];
let recycling = false;
let lastCheckedPath = '';

const bytes = value => {
  if (!Number.isFinite(value)) return '—';
  for (const [unit, divisor] of [['TiB', 2 ** 40], ['GiB', 2 ** 30], ['MiB', 2 ** 20], ['KiB', 1024]]) {
    if (value >= divisor) return (value / divisor).toFixed(value >= divisor * 10 ? 1 : 2) + ' ' + unit;
  }
  return value + ' B';
};
const date = value => new Date(value).toLocaleString('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false });
const last = value => value.split('/').pop();
const url = (path, params = {}) => path + '?' + new URLSearchParams(params);
const fileUrl = (item, preview = false) => url('/api/file', { path: item.Path, preview: preview ? '1' : '0' });

async function api(path, method = 'GET', payload) {
  const headers = { 'X-SpareDrive': '1' };
  let body;
  if (payload instanceof Blob) {
    body = payload;
  } else if (payload !== undefined) {
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify(payload);
  }
  const response = await fetch(path, { method, headers, body, cache: 'no-store' });
  const data = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error(data.error || '请求失败（' + response.status + '）');
  return data;
}

let toastTimer;
function toast(message) {
  $('toast').textContent = String(message);
  $('toast').hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { $('toast').hidden = true; }, 4500);
}

function element(tag, className, label) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (label !== undefined) node.textContent = label;
  return node;
}

function replace(node, ...children) {
  node.textContent = '';
  node.append(...children);
}

function button(label, handler, className) {
  const node = element('button', className, label);
  node.type = 'button';
  node.addEventListener('click', () => Promise.resolve().then(handler).catch(error => toast(error.message)));
  return node;
}

function download(item, className = 'button subtle') {
  const node = element('a', className, '下载');
  node.href = fileUrl(item);
  node.download = item.Name;
  return node;
}

function modal(title, body, wide = false) {
  $('dialog-title').textContent = title;
  replace($('dialog-body'), body);
  $('dialog').classList.toggle('wide', wide);
  if (!$('dialog').open) $('dialog').showModal();
}

function closeModal() { if ($('dialog').open) $('dialog').close(); }

function form(title, fields, submit, handler) {
  const form = element('form', 'dialog-form');
  for (const field of fields) {
    const label = element('label', '', field.label);
    const input = element('input');
    for (const [name, value] of Object.entries(field.attributes)) input.setAttribute(name, value);
    input.required = true;
    label.append(input);
    form.append(label);
  }
  const status = element('p', 'muted');
  status.setAttribute('role', 'status');
  const save = element('button', 'primary', submit);
  save.type = 'submit';
  form.append(save, status);
  form.addEventListener('submit', async event => {
    event.preventDefault();
    status.textContent = '';
    save.disabled = true;
    try { await handler(Object.fromEntries(new FormData(form))); }
    catch (error) { status.textContent = error.message; }
    finally { save.disabled = false; }
  });
  modal(title, form);
}

async function copy(value) {
  if (navigator.clipboard && window.isSecureContext) {
    await navigator.clipboard.writeText(value);
    return;
  }
  const target = element('textarea', 'sr-only');
  target.value = value;
  ($('dialog').open ? $('dialog') : document.body).append(target);
  target.select();
  const copied = document.execCommand('copy');
  target.remove();
  if (!copied) throw new Error('请手动复制链接');
}

function showLogin() {
  form('管理员登录', [{ label: '手机 App 上的管理员口令', attributes: { name: 'password', type: 'password', autocomplete: 'current-password', maxlength: 128 } }],
    '登录', async ({ password }) => {
      await api('/api/login', 'POST', { Password: password });
      closeModal();
      await refresh();
    });
}

function choose(dir) {
  selection.clear();
  lastCheckedPath = '';
  state.dir = dir;
  state.query = '';
  $('query').value = '';
  refresh().catch(error => toast(error.message));
}

async function refresh() {
  const nonce = ++state.nonce;
  const [session, parts] = await Promise.all([api('/api/info'), api('/api/partitions')]);
  if (nonce !== state.nonce) return;
  state.admin = session.Admin;
  state.public = session.Public;
  state.free = session.Free;
  state.trashDays = session.TrashDays || 0;
  state.parts = parts;
  if (state.dir && !parts.some(part => part.Name === state.dir.split('/')[0])) state.dir = '';
  renderNav();
  const items = await api(url('/api/list', { path: state.dir, q: state.query }));
  if (nonce !== state.nonce) return;
  state.entries = items;
  renderFiles();
}

function renderNav() {
  const access = $('access');
  access.className = 'access ' + (state.admin ? 'is-admin' : state.public ? 'is-public' : 'is-lan');
  $('role').textContent = state.admin ? '管理员 · 局域网' : (state.public ? '访客 · 公网只读' : '访客 · 局域网只读');
  $('account').hidden = state.public;
  $('account').textContent = state.admin ? '退出登录' : '管理员登录';
  for (const id of ['management', 'storage', 'add-partition']) $(id).hidden = !state.admin;
  $('free').textContent = bytes(state.free);

  const list = $('partitions');
  const any = button('全部文件', () => choose(''), 'nav-item' + (!state.dir ? ' active' : ''));
  if (!state.dir) any.setAttribute('aria-current', 'location');
  replace(list, any);
  for (const part of state.parts) {
    const active = part.Name === state.dir.split('/')[0];
    const item = button('', () => choose(part.Name), 'nav-item' + (active ? ' active' : ''));
    item.title = part.Name;
    item.append(element('span', '', part.Name));
    if (state.admin) item.append(element('small', '', part.Public ? '公开' : '私密'));
    if (active) item.setAttribute('aria-current', 'location');
    list.append(item);
  }
}

function kindClass(item) {
  if (item.Dir) return ' directory';
  const type = item.Preview || 'other';
  if (type === 'markdown' || type === 'text') return ' kind-text';
  if (['image', 'video', 'audio', 'pdf'].includes(type)) return ' kind-' + type;
  return '';
}

function renderFiles() {
  const part = state.parts.find(p => p.Name === state.dir);
  const crumbs = $('breadcrumbs');
  replace(crumbs, button('全部文件', () => choose('')));
  let prefix = '';
  for (const segment of state.dir ? state.dir.split('/') : []) {
    prefix = prefix ? prefix + '/' + segment : segment;
    const target = prefix;
    crumbs.append(element('span', '', '›'), button(segment, () => choose(target)));
  }
  $('actions').hidden = !state.admin || !state.dir;
  $('visibility').hidden = !part;
  $('visibility').textContent = part && part.Public ? '设为私密' : '设为公开';
  $('title').textContent = state.query ? '搜索结果' : (state.dir ? last(state.dir) : '全部文件');

  let items = state.entries;
  if (!state.dir && !state.query) {
    items = state.parts.map(p => ({ Name: p.Name, Path: p.Name, Dir: true, Partition: p }));
  }
  const filter = $('filter').value;
  if (filter) {
    items = items.filter(item => {
      const type = item.Dir ? 'dir' : item.Preview || 'other';
      return type === filter || filter === 'text' && type === 'markdown';
    });
  }
  const sort = $('sort').value;
  const nameOrder = (a, b) => a.Name.localeCompare(b.Name, 'zh-CN', { numeric: true });
  items = [...items].sort((a, b) => Number(b.Dir) - Number(a.Dir) ||
    (sort === 'size' ? (b.Size || 0) - (a.Size || 0) : sort === 'modified' ? Date.parse(b.Modified || 0) - Date.parse(a.Modified || 0) : 0) || nameOrder(a, b));
  $('summary').textContent = state.query ? '“' + state.query + '” · ' + items.length + ' 个结果' : items.length + (state.dir ? ' 个项目' : ' 个分区');
  visibleItems = items;
  const visiblePaths = new Set(items.map(item => item.Path));
  if (!visiblePaths.has(lastCheckedPath)) lastCheckedPath = '';
  for (const name of selection.keys()) {
    if (!visiblePaths.has(name)) selection.delete(name);
  }
  const rows = document.createDocumentFragment();
  items.forEach((item, index) => rows.append(fileRow(item, index)));
  replace($('files'), rows);
  renderSelection();
  $('empty').hidden = items.length > 0;
  if (items.length > 0) return;

  const emptyAction = $('empty-action');
  emptyAction.hidden = true;
  if (state.query || filter) {
    $('empty-title').textContent = '没有匹配的项目';
    $('empty-body').textContent = '试试其他关键词或文件类型。';
  } else if (state.admin) {
    $('empty-title').textContent = state.dir ? '这个文件夹是空的' : '先创建一个分区';
    $('empty-body').textContent = state.dir ? '拖入文件，或从设备选择文件。' : '分区对应手机上的一级文件夹，新建后默认为私密。';
    emptyAction.hidden = false;
    emptyAction.textContent = state.dir ? '选择文件' : '新建分区';
    emptyAction.onclick = () => state.dir ? $('picker').click() : createFolder('');
  } else {
    $('empty-title').textContent = state.dir ? '这个文件夹是空的' : '暂无公开分区';
    $('empty-body').textContent = state.dir ? '' : '分区公开后，访客可以在这里查看文件。';
  }
}

function syncRowCheckboxes() {
  const rows = $('files').children;
  for (let i = 0; i < rows.length; i++) {
    const item = visibleItems[i];
    if (!item) continue;
    const checked = selection.has(item.Path);
    rows[i].classList.toggle('is-selected', checked);
    const input = rows[i].querySelector('input[type="checkbox"]');
    if (input) input.checked = checked;
  }
}

function fileRow(item, index) {
  const row = element('div', 'file-row');
  const select = element('label', 'file-check');
  const checkbox = element('input');
  checkbox.type = 'checkbox';
  checkbox.setAttribute('aria-label', '选择 ' + item.Name);
  checkbox.checked = selection.has(item.Path);
  row.classList.toggle('is-selected', checkbox.checked);
  let shiftPressed = false;
  checkbox.addEventListener('click', event => { shiftPressed = event.shiftKey; });
  checkbox.onchange = () => {
    const anchorIndex = shiftPressed ? visibleItems.findIndex(previous => previous.Path === lastCheckedPath) : -1;
    if (anchorIndex >= 0 && anchorIndex !== index) {
      const start = Math.min(anchorIndex, index);
      const end = Math.max(anchorIndex, index);
      let hitLimit = false;
      for (let i = start; i <= end; i++) {
        const target = visibleItems[i];
        if (!target) continue;
        if (checkbox.checked) {
          if (!selection.has(target.Path)) {
            if (selection.size >= selectionLimit) { hitLimit = true; break; }
            selection.set(target.Path, target);
          }
        } else {
          selection.delete(target.Path);
        }
      }
      if (hitLimit) toast('每次最多选择 200 个项目');
      lastCheckedPath = item.Path;
      syncRowCheckboxes();
      renderSelection();
      return;
    }
    if (checkbox.checked && selection.size >= selectionLimit) {
      checkbox.checked = false;
      toast('每次最多选择 200 个项目');
    }
    if (checkbox.checked) selection.set(item.Path, item);
    else selection.delete(item.Path);
    lastCheckedPath = item.Path;
    row.classList.toggle('is-selected', checkbox.checked);
    renderSelection();
  };
  select.append(checkbox);

  const ext = item.Name.includes('.') ? item.Name.split('.').pop().slice(0, 4).toUpperCase() : '文件';
  const kind = element('span', 'file-kind' + kindClass(item), item.Dir ? '目录' : ext);
  if (item.Thumb) {
    const image = element('img');
    image.alt = '';
    image.loading = 'lazy';
    image.addEventListener('load', () => replace(kind, image), { once: true });
    image.addEventListener('error', () => image.remove(), { once: true });
    image.src = url('/api/thumb', { path: item.Path });
    kind.append(image);
  }

  const title = element('span', 'filename-copy');
  title.append(element('strong', '', item.Name));
  if (state.query || item.Partition && state.admin) {
    title.append(element('small', '', state.query ? item.Path : item.Partition.Public ? '公开分区' : '私密分区'));
  }
  const sizeText = item.Dir ? '文件夹' : bytes(item.Size);
  const dateText = item.Modified ? date(item.Modified) : '';
  const submeta = dateText ? sizeText + ' · ' + dateText : sizeText;
  title.append(element('small', 'file-submeta', submeta));

  const open = button('', () => item.Dir ? choose(item.Path) : preview(item), 'filename');
  open.title = item.Name;
  open.append(kind, title);

  const actions = element('div', 'file-actions');
  actions.append(item.Dir ? button('下载', () => archiveItems([item]), 'subtle') : download(item, 'button subtle'));
  if (state.admin) {
    const menu = element('details');
    const trigger = element('summary', '', '⋯');
    trigger.setAttribute('aria-label', item.Name + ' 的更多操作');
    const options = element('div', 'menu');
    const option = (label, callback, css) => button(label, () => { menu.open = false; return callback(); }, css);
    options.append(option('重命名', () => rename(item)));
    if (!item.Dir) options.append(option('临时分享', () => createShare(item)));
    options.append(option('移到回收站', () => recycle(item), 'danger'));
    menu.append(trigger, options);
    actions.append(menu);
  }
  row.append(
    select,
    open,
    element('span', 'file-size', item.Dir ? '—' : bytes(item.Size)),
    element('time', 'file-date', item.Modified ? date(item.Modified) : '—'),
    actions
  );
  return row;
}

function renderSelection() {
  const count = selection.size;
  const all = $('selection-all');
  all.disabled = !visibleItems.length || recycling;
  all.checked = count > 0 && count === visibleItems.length;
  all.indeterminate = count > 0 && !all.checked;
  $('selection-bar').hidden = !count;
  $('selection-count').textContent = '已选 ' + count + ' 项';
  $('selection-download').disabled = recycling;
  $('selection-trash').hidden = !state.admin;
  $('selection-trash').disabled = recycling;
}

function archiveItems(items) {
  if (!items.length) return;
  if (items.length === 1 && !items[0].Dir) {
    download(items[0]).click();
    return;
  }
  const request = element('form');
  request.method = 'post';
  request.action = '/api/archive';
  request.target = 'archive-result';
  const paths = element('input');
  paths.type = 'hidden';
  paths.name = 'paths';
  paths.value = JSON.stringify(items.map(item => item.Path));
  request.append(paths);
  document.body.append(request);
  request.submit();
  request.remove();
}

async function recycleSelected() {
  const paths = [...selection.keys()];
  if (!paths.length || recycling || !state.admin || !confirm('把选中的 ' + paths.length + ' 个项目移到回收站？')) return;
  recycling = true;
  renderSelection();
  try {
    const result = await api('/api/items', 'DELETE', { Paths: paths });
    const failures = Object.entries(result.Failed || {});
    for (const [name] of selection) {
      if ((result.Removed || []).some(removed => name === removed || name.startsWith(removed + '/'))) selection.delete(name);
    }
    const firstError = failures.length ? '，' + failures.length + ' 项失败（' + last(failures[0][0]) + '：' + failures[0][1] + '）' : '';
    toast('已移到回收站 ' + (result.Removed || []).length + ' 项' + firstError);
    await refresh();
  } finally {
    recycling = false;
    renderSelection();
  }
}

function createFolder(parent) {
  form(parent ? '新建文件夹' : '新建分区', [{ label: '名称', attributes: { name: 'name', maxlength: 100 } }],
    '创建', async ({ name }) => {
      const target = parent ? parent + '/' + name : name;
      await api('/api/folder', 'POST', { Path: target });
      closeModal();
      choose(parent || target);
    });
}

function rename(item) {
  form('重命名', [{ label: '新名称', attributes: { name: 'name', maxlength: 100, value: item.Name } }],
    '保存', async ({ name }) => {
      await api('/api/item', 'PATCH', { Path: item.Path, Name: name });
      closeModal();
      if (state.dir === item.Path) state.dir = item.Path.split('/').slice(0, -1).concat(name).join('/');
      await refresh();
    });
}

async function recycle(item) {
  if (!confirm('把“' + item.Name + '”移到回收站？')) return;
  await api(url('/api/item', { path: item.Path }), 'DELETE');
  toast('已移到回收站');
  await refresh();
}

function renderMarkdown(source) {
  const box = element('article', 'markdown');
  let code;
  for (const line of source.split(/\r?\n/)) {
    if (line.startsWith('\x60\x60\x60')) {
      if (code) { code = undefined; }
      else { code = element('pre'); box.append(code); }
    } else if (code) {
      code.append(document.createTextNode(line + '\n'));
    } else if (line) {
      const heading = /^(#{1,6})\s+(.+)$/.exec(line);
      box.append(element(heading ? (heading[1].length === 1 ? 'h3' : 'h4') : 'p', '', heading ? heading[2] : line));
    }
  }
  return box;
}

async function preview(item) {
  const kind = item.Preview;
  const box = element('div', 'preview-wrap');
  const metaParts = [];
  if (Number.isFinite(item.Size)) metaParts.push(bytes(item.Size));
  if (item.Modified) metaParts.push(date(item.Modified));
  const foot = element('div', 'preview-foot');
  foot.append(element('span', 'preview-meta', metaParts.join(' · ')), download(item, 'button primary'));

  if (!kind || (kind === 'text' || kind === 'markdown') && item.Size > 2 * 2 ** 20) {
    box.append(element('p', 'muted', kind ? '文本超过 2 MiB，请下载查看。' : '此文件类型暂不支持在线预览，可直接下载查看。'), foot);
    modal(item.Name, box);
    return;
  }
  if (kind === 'text' || kind === 'markdown') {
    const response = await fetch(fileUrl(item, true));
    if (!response.ok) throw new Error('预览暂不可用');
    const source = await response.text();
    box.append(kind === 'text' ? element('pre', '', source) : renderMarkdown(source));
  } else {
    const media = element({ image: 'img', video: 'video', audio: 'audio', pdf: 'iframe' }[kind], 'preview');
    if (kind === 'video' || kind === 'audio') { media.controls = true; media.preload = 'metadata'; }
    if (kind === 'image') media.alt = item.Name;
    if (kind === 'pdf') media.title = item.Name;
    media.src = fileUrl(item, true);
    box.append(media);
  }
  box.append(foot);
  modal(item.Name, box, true);
}

function createShare(item) {
  form('分享“' + item.Name + '”', [
    { label: '有效期（小时）', attributes: { name: 'hours', type: 'number', min: 1, max: 720, value: 24 } },
    { label: '下载次数上限', attributes: { name: 'count', type: 'number', min: 1, max: 1000, value: 5 } }
  ], '生成链接', async ({ hours, count }) => {
    const result = await api('/api/shares', 'POST', { Path: item.Path, Hours: Number(hours), Count: Number(count) });
    const session = await api('/api/info');
    const link = (session.PublicURL || location.origin) + '/s/' + result.Share.ID;
    const panel = element('div', 'dialog-form');
    panel.append(element('p', 'muted', session.PublicURL ? '发送公网链接和提取码。' : '当前链接可在局域网使用。可在手机 App 开启公网访问后重新复制链接。'));
    const text = element('input');
    text.value = link;
    text.readOnly = true;
    text.setAttribute('aria-label', '分享链接');
    const code = '提取码 ' + result.Code;
    panel.append(text, element('p', '', code), button('复制链接和提取码', async () => { await copy(link + '\n' + code); toast('已复制'); }, 'primary'));
    modal('分享链接已生成', panel);
  });
}

async function collection(type) {
  const data = await api('/api/' + type);
  const titles = { shares: '临时分享', trash: '回收站', upload: '待续传' };
  if (!data.length) { modal(titles[type], element('p', 'muted', '这里还没有项目。')); return; }
  const box = element('ul', 'collection');
  const session = type === 'shares' ? await api('/api/info') : undefined;
  for (const item of data) {
    const row = element('li');
    row.append(element('span', '', item.Target || item.Path));
    const query = url('/api/' + type, { id: item.ID });
    const action = (label, method, question, css = 'subtle') => button(label, async () => {
      if (question && !confirm(question)) return;
      await api(query, method);
      await collection(type);
      await refresh();
    }, css);
    if (type === 'trash') {
      if (state.trashDays) {
        row.append(element('small', 'muted', '预计清理 ' + date((item.Removed + state.trashDays * 86400) * 1000)));
      }
      row.append(action('恢复', 'POST'), action('永久删除', 'DELETE', '永久删除该项目？', 'subtle danger'));
    }
    if (type === 'shares') {
      row.append(element('small', 'muted', '剩余 ' + item.Remaining + ' 次 · 至 ' + date(item.Expires * 1000)));
      row.append(button('复制链接', async () => { await copy((session.PublicURL || location.origin) + '/s/' + item.ID); toast('已复制链接'); }, 'subtle'));
      row.append(action('撤销', 'DELETE', '撤销此分享？', 'subtle danger'));
    }
    if (type === 'upload') {
      row.append(element('small', 'muted', bytes(item.Offset) + ' / ' + bytes(item.Size)));
      row.append(button('选择原文件续传', () => {
        const target = item.Target.slice(0, item.Target.lastIndexOf('/'));
        $('picker').dataset.dir = target;
        $('picker').click();
      }, 'subtle'), action('取消', 'DELETE', '删除已上传的残片？', 'subtle danger'));
    }
    box.append(row);
  }
  modal(titles[type], box);
}

const chunkSize = 1024 * 1024;

function progress(note, done, total) {
  const pct = total ? Math.min(100, Math.round(done / total * 100)) : 100;
  $('transfer-note').textContent = note + (total > 1 ? ' · ' + pct + '%' : '');
  $('progress').value = pct;
}

async function hash(file) {
  const encoder = sha256.create();
  for (let offset = 0; offset < file.size; offset += chunkSize) {
    const part = file.slice(offset, offset + chunkSize);
    const buffer = part.arrayBuffer ? await part.arrayBuffer() : await new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result);
      reader.onerror = () => reject(reader.error);
      reader.readAsArrayBuffer(part);
    });
    const chunk = new Uint8Array(buffer);
    encoder.update(chunk);
    progress('计算 SHA-256', offset + chunk.length, file.size);
  }
  return encoder.hex();
}

async function sendFiles(files, target = state.dir) {
  if (!state.admin || !target || !files.length || state.busy) return;
  state.busy = true;
  $('transfer').hidden = false;
  $('upload').disabled = true;
  try {
    let count = 0;
    for (const file of files) {
      $('transfer-name').textContent = file.name;
      progress('准备上传', 0, 1);
      try {
        const digest = await hash(file);
        let upload = await api('/api/upload', 'POST', { Path: target + '/' + file.name, Size: file.size, Digest: digest });
        while (upload.Offset < file.size) {
          const chunk = file.slice(upload.Offset, upload.Offset + chunkSize);
          upload = await api(url('/api/upload', { id: upload.ID, offset: upload.Offset }), 'PUT', chunk);
          progress('上传 ' + bytes(upload.Offset) + ' / ' + bytes(file.size), upload.Offset, file.size);
        }
        progress('设备正在校验 SHA-256', file.size, file.size);
        await api(url('/api/upload', { id: upload.ID }), 'POST');
        count++;
      } catch (error) {
        toast(file.name + ' · ' + error.message);
      }
    }
    if (count === files.length) toast('已上传 ' + count + ' 个文件');
    await refresh();
  } finally {
    state.busy = false;
    $('transfer').hidden = true;
    $('upload').disabled = false;
  }
}

function bindDrive() {
  $('selection-all').onchange = event => {
    selection.clear();
    lastCheckedPath = '';
    if (event.currentTarget.checked) {
      for (const item of visibleItems.slice(0, selectionLimit)) selection.set(item.Path, item);
      if (visibleItems.length > selectionLimit) toast('已选择当前列表的前 200 项');
    }
    syncRowCheckboxes();
    renderSelection();
  };
  $('selection-clear').onclick = () => {
    selection.clear();
    lastCheckedPath = '';
    syncRowCheckboxes();
    renderSelection();
  };
  $('selection-download').onclick = () => archiveItems([...selection.values()]);
  $('selection-trash').onclick = () => recycleSelected().catch(error => toast(error.message));
  $('archive-result').onload = () => {
    const body = $('archive-result').contentDocument?.body?.textContent;
    try {
      const result = JSON.parse(body || '{}');
      if (result.error) toast(result.error);
    } catch (_) {}
  };
  $('account').onclick = async () => {
    if (!state.admin) { showLogin(); return; }
    try { await api('/api/logout', 'POST'); choose(''); } catch (error) { toast(error.message); }
  };
  $('add-partition').onclick = () => createFolder('');
  $('folder').onclick = () => createFolder(state.dir);
  $('upload').onclick = () => $('picker').click();
  $('photos').onclick = () => $('album').click();
  $('visibility').onclick = async () => {
    const part = state.parts.find(value => value.Name === state.dir);
    if (!part || !part.Public && !confirm('公开后，所有访客都可以浏览和下载该分区的文件。继续？')) return;
    try { await api('/api/folder', 'PATCH', { Path: part.Name, Public: !part.Public }); await refresh(); }
    catch (error) { toast(error.message); }
  };
  for (const id of ['picker', 'album']) {
    $(id).onchange = event => {
      const picker = event.currentTarget;
      const files = [...picker.files];
      const dir = picker.dataset.dir || state.dir;
      delete picker.dataset.dir;
      picker.value = '';
      if (files.length) { closeModal(); sendFiles(files, dir).catch(error => toast(error.message)); }
    };
    $(id).addEventListener('cancel', () => { delete $(id).dataset.dir; });
  }
  for (const [id, type] of [['share-list', 'shares'], ['trash', 'trash'], ['uploads', 'upload']]) {
    $(id).onclick = () => collection(type).catch(error => toast(error.message));
  }
  $('search-form').onsubmit = event => {
    event.preventDefault();
    state.query = $('query').value.trim();
    selection.clear();
    lastCheckedPath = '';
    refresh().catch(error => toast(error.message));
  };
  $('query').addEventListener('search', () => {
    if (!$('query').value && state.query) choose(state.dir);
  });
  $('filter').onchange = renderFiles;
  $('sort').onchange = renderFiles;
  const panel = document.querySelector('.file-panel');
  document.addEventListener('dragover', event => {
    if (event.dataTransfer.types.includes('Files')) event.preventDefault();
    if (state.admin && state.dir && panel.contains(event.target)) panel.classList.add('dragging');
  });
  document.addEventListener('dragleave', event => {
    if (panel.contains(event.target) && !panel.contains(event.relatedTarget)) panel.classList.remove('dragging');
  });
  document.addEventListener('drop', event => {
    if (!event.dataTransfer.files.length) return;
    event.preventDefault();
    panel.classList.remove('dragging');
    if (panel.contains(event.target)) sendFiles([...event.dataTransfer.files]).catch(error => toast(error.message));
  });
  $('close-dialog').onclick = closeModal;
  $('dialog').addEventListener('close', () => replace($('dialog-body')));
  $('dialog').addEventListener('click', event => {
    if (event.target === $('dialog')) closeModal();
  });
  document.addEventListener('click', event => {
    document.querySelectorAll('details[open]').forEach(menu => {
      if (!menu.contains(event.target)) menu.open = false;
    });
  });
  document.addEventListener('keydown', event => {
    if (event.key === 'Escape') {
      document.querySelectorAll('details[open]').forEach(menu => { menu.open = false; });
    }
  });
  const code = new URLSearchParams(location.hash.slice(1)).get('owner');
  if (code === null) {
    refresh().catch(error => toast(error.message));
  } else {
    history.replaceState(null, '', location.pathname + location.search);
    api('/api/owner-login', 'POST', { Code: code })
      .then(() => toast('已登录管理员'))
      .catch(error => toast(error.message))
      .then(refresh).catch(error => toast(error.message));
  }
}

function bindShare(id) {
  $('drive').hidden = true;
  $('shared').hidden = false;
  const link = '/api/share/' + encodeURIComponent(id);
  $('extract').onsubmit = async event => {
    event.preventDefault();
    $('shared-download').hidden = true;
    $('shared-name').hidden = true;
    try {
      const item = await api(link, 'POST', { Code: $('code').value });
      $('shared-name').textContent = item.Name + ' · ' + bytes(item.Size);
      $('shared-name').hidden = false;
      $('shared-download').href = link;
      $('shared-download').download = item.Name;
      $('shared-download').hidden = false;
      $('share-status').textContent = '';
    } catch (error) { $('share-status').textContent = error.message; }
  };
}

if (location.pathname.startsWith('/s/')) bindShare(location.pathname.slice(3));
else bindDrive();
