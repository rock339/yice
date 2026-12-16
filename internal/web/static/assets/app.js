(() => {
  'use strict';

  const app = document.getElementById('app');
  const state = {
    initialized: null,
    user: null,
    session: null,
    csrf: '',
    route: '/admin',
  };

  const NAV = [
    ['/admin', '概览'],
    ['/admin/users', '用户'],
    ['/admin/sessions', '会话与令牌'],
    ['/admin/settings', '设置'],
    ['/admin/audit', '审计'],
  ];

  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, (c) => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
    }[c]));
  }

  function fmtTime(s) {
    if (!s) return '—';
    const d = new Date(s);
    if (Number.isNaN(d.getTime())) return s;
    return d.toLocaleString('zh-CN', { hour12: false });
  }

  function fmtBytes(n) {
    if (!n && n !== 0) return '—';
    if (n < 1024) return n + ' B';
    if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' KiB';
    return (n / 1024 / 1024).toFixed(1) + ' MiB';
  }

  async function api(method, path, body, opts) {
    opts = opts || {};
    const headers = {};
    const unsafe = !['GET', 'HEAD', 'OPTIONS'].includes(method);
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    if (unsafe && state.csrf) headers['X-CSRF-Token'] = state.csrf;
    if (opts.headers) Object.assign(headers, opts.headers);
    const init = { method, credentials: 'same-origin', headers };
    if (opts.rawBody !== undefined) {
      init.body = opts.rawBody;
    } else if (body !== undefined) {
      init.body = JSON.stringify(body);
    }
    const res = await fetch(path, init);
    const text = await res.text();
    let data = null;
    if (text) { try { data = JSON.parse(text); } catch (_) { data = null; } }
    if (!res.ok) {
      const err = new Error((data && data.error && data.error.message) || ('请求失败 (' + res.status + ')'));
      err.status = res.status;
      err.code = data && data.error && data.error.code;
      err.details = data && data.error && data.error.details;
      if ((res.status === 401 || err.code === 'session_revoked' || err.code === 'account_disabled') && !opts.noAuthRedirect && !path.startsWith('/api/v1/auth/login')) {
        state.user = null; state.session = null; state.csrf = '';
        navigate('/admin/login', true);
      }
      throw err;
    }
    return data;
  }

  function navigate(path, replace) {
    if (replace) history.replaceState(null, '', path);
    else history.pushState(null, '', path);
    renderRoute();
  }

  function setAlert(el, message, kind) {
    if (!el) return;
    if (!message) { el.hidden = true; el.textContent = ''; el.className = 'alert'; return; }
    el.hidden = false;
    el.textContent = message;
    el.className = 'alert ' + (kind === 'ok' ? 'ok' : kind === 'warn' ? 'warn' : 'error');
  }

  function authCardHTML(title, hint, fields, submitLabel, extra) {
    return `<div class="auth-shell"><form class="auth-card" id="authForm">
      <div><h1>${esc(title)}</h1><p>${esc(hint || '')}</p></div>
      <div class="alert" id="authAlert" hidden></div>
      ${fields}
      <button class="primary" type="submit">${esc(submitLabel)}</button>
      ${extra || ''}
    </form></div>`;
  }

  async function loadSession() {
    const me = await api('GET', '/api/v1/auth/me', undefined, { noAuthRedirect: true });
    state.user = me.user;
    state.session = me.session || null;
    state.csrf = me.csrf_token || '';
    return me;
  }

  async function init() {
    try {
      const st = await api('GET', '/api/v1/setup/status', undefined, { noAuthRedirect: true });
      state.initialized = st.initialized;
      await renderRoute();
    } catch (err) {
      app.innerHTML = `<div class="auth-shell"><div class="auth-card"><h1>加载失败</h1><div class="alert error">${esc(err.message)}</div><button id="retry">重试</button></div></div>`;
      const b = document.getElementById('retry');
      if (b) b.addEventListener('click', init);
    }
  }

  function currentPath() {
    let p = location.pathname;
    if (p === '/admin' || p === '/admin/') return '/admin';
    if (p.startsWith('/admin/')) return p.replace(/\/+$/, '');
    return '/admin';
  }

  async function renderRoute() {
    const path = currentPath();
    state.route = path;
    if (!state.initialized) {
      if (path !== '/admin/setup') { navigate('/admin/setup', true); return; }
      return renderSetup();
    }
    if (path === '/admin/setup') { navigate('/admin/login', true); return; }
    if (path === '/admin/login') {
      if (state.user) { navigate('/admin', true); return; }
      const token = new URLSearchParams(location.search).get('token');
      if (token) return renderReset(token);
      return renderLogin();
    }
    // Protected routes.
    if (!state.user) {
      try { await loadSession(); }
      catch (_) { navigate('/admin/login', true); return; }
    }
    renderShell();
    if (path === '/admin') return renderOverview();
    if (path === '/admin/users') return renderUsers();
    if (path === '/admin/sessions') return renderSessions();
    if (path === '/admin/settings') return renderSettings();
    if (path === '/admin/audit') return renderAudit();
    navigate('/admin', true);
  }

  function renderSetup() {
    app.innerHTML = authCardHTML(
      '初始化一册',
      '凭服务端 setup-token 文件或启动日志中的一次性令牌创建唯一 owner，不设默认密码。',
      `<label>Setup token<input id="token" class="mono" autocomplete="off" required></label>
       <label>用户名<input id="username" autocomplete="username" required minlength="2" maxlength="64"></label>
       <label>邮箱（可选）<input id="email" type="email" autocomplete="email"></label>
       <label>密码（至少 10 位）<input id="password" type="password" minlength="10" autocomplete="new-password" required></label>`,
      '创建 Owner'
    );
    const alertEl = document.getElementById('authAlert');
    document.getElementById('authForm').addEventListener('submit', async (e) => {
      e.preventDefault();
      const btn = e.target.querySelector('button[type=submit]');
      btn.disabled = true;
      try {
        await api('POST', '/api/v1/setup', {
          token: document.getElementById('token').value.trim(),
          username: document.getElementById('username').value.trim(),
          email: document.getElementById('email').value.trim(),
          password: document.getElementById('password').value,
        }, { noAuthRedirect: true });
        state.initialized = true;
        await loadSession();
        navigate('/admin', true);
      } catch (err) {
        setAlert(alertEl, err.message, 'error');
      } finally { btn.disabled = false; }
    });
  }

  function renderLogin() {
    app.innerHTML = authCardHTML(
      '一册 · 管理后台',
      '使用用户名或邮箱登录',
      `<label>用户名或邮箱<input id="login" autocomplete="username" required></label>
       <label>密码<input id="password" type="password" autocomplete="current-password" required></label>`,
      '登录',
      `<button type="button" class="link-btn" id="forgotBtn">忘记密码？</button>`
    );
    const alertEl = document.getElementById('authAlert');
    document.getElementById('forgotBtn').addEventListener('click', renderForgot);
    document.getElementById('authForm').addEventListener('submit', async (e) => {
      e.preventDefault();
      const btn = e.target.querySelector('button[type=submit]');
      btn.disabled = true;
      try {
        const res = await api('POST', '/api/v1/auth/login', {
          login: document.getElementById('login').value.trim(),
          password: document.getElementById('password').value,
        }, { noAuthRedirect: true });
        state.csrf = res.csrf_token || '';
        await loadSession();
        navigate('/admin', true);
      } catch (err) {
        setAlert(alertEl, err.message, 'error');
      } finally { btn.disabled = false; }
    });
  }

  function renderForgot() {
    app.innerHTML = authCardHTML(
      '找回密码',
      '提交邮箱后，已配置 SMTP 时会发送 15 分钟有效的一次性重置链接；未配置时请在宿主机执行 yice admin reset-password。',
      `<label>邮箱<input id="email" type="email" autocomplete="email" required></label>`,
      '发送重置链接',
      `<button type="button" class="link-btn" id="backBtn">返回登录</button>`
    );
    const alertEl = document.getElementById('authAlert');
    document.getElementById('backBtn').addEventListener('click', () => renderLogin());
    document.getElementById('authForm').addEventListener('submit', async (e) => {
      e.preventDefault();
      const btn = e.target.querySelector('button[type=submit]');
      btn.disabled = true;
      try {
        await api('POST', '/api/v1/auth/password/forgot', { email: document.getElementById('email').value.trim() }, { noAuthRedirect: true });
        setAlert(alertEl, '已受理。如账户存在且已配置 SMTP，重置邮件会尽快送达。', 'ok');
      } catch (err) {
        setAlert(alertEl, err.message, 'error');
      } finally { btn.disabled = false; }
    });
  }

  function renderReset(token) {
    app.innerHTML = authCardHTML(
      '重置密码',
      '设置新密码后，所有现有会话与 API token 都会被吊销。',
      `<label>一次性令牌<input id="token" class="mono" value="${esc(token)}" autocomplete="off" required></label>
       <label>新密码（至少 10 位）<input id="new_password" type="password" minlength="10" autocomplete="new-password" required></label>`,
      '设置新密码',
      `<button type="button" class="link-btn" id="backBtn">返回登录</button>`
    );
    const alertEl = document.getElementById('authAlert');
    document.getElementById('backBtn').addEventListener('click', () => { history.replaceState(null, '', '/admin/login'); renderLogin(); });
    document.getElementById('authForm').addEventListener('submit', async (e) => {
      e.preventDefault();
      const btn = e.target.querySelector('button[type=submit]');
      btn.disabled = true;
      try {
        await api('POST', '/api/v1/auth/password/reset', {
          token: document.getElementById('token').value.trim(),
          new_password: document.getElementById('new_password').value,
        }, { noAuthRedirect: true });
        history.replaceState(null, '', '/admin/login');
        renderLogin();
        setAlert(document.getElementById('authAlert'), '密码已重置，请使用新密码登录。', 'ok');
      } catch (err) {
        setAlert(alertEl, err.message, 'error');
      } finally { btn.disabled = false; }
    });
  }

  function renderShell() {
    app.innerHTML = `
      <div class="layout">
        <aside class="sidebar">
          <div class="brand"><h1>一册</h1><span>管理后台</span></div>
          <nav class="side-nav" id="sideNav">
            ${NAV.map(([path, label]) => `<a href="${path}" data-path="${path}" class="${state.route === path ? 'active' : ''}">${esc(label)}</a>`).join('')}
          </nav>
          <div class="side-foot">
            <div class="who">${esc(state.user.username)}${state.user.email ? '<br>' + esc(state.user.email) : ''}</div>
            <button type="button" class="small" id="logoutBtn">退出登录</button>
          </div>
        </aside>
        <main class="content" id="view"></main>
      </div>`;
    document.getElementById('sideNav').addEventListener('click', (e) => {
      const a = e.target.closest('a[data-path]');
      if (!a) return;
      e.preventDefault();
      navigate(a.dataset.path);
    });
    document.getElementById('logoutBtn').addEventListener('click', async () => {
      try { await api('POST', '/api/v1/auth/logout'); } catch (_) {}
      state.user = null; state.session = null; state.csrf = '';
      navigate('/admin/login', true);
    });
  }

  function viewAlert() {
    return {
      ok: (m) => setAlert(document.getElementById('viewAlert'), m, 'ok'),
      err: (e) => setAlert(document.getElementById('viewAlert'), e.message || String(e), 'error'),
      warn: (m) => setAlert(document.getElementById('viewAlert'), m, 'warn'),
      clear: () => setAlert(document.getElementById('viewAlert'), ''),
    };
  }

  async function renderOverview() {
    const view = document.getElementById('view');
    view.innerHTML = `<div class="stack"><div class="page-head"><div><h2>概览</h2><p>实例状态、调度器心跳与最近备份</p></div><button id="backupNow" class="primary">立即备份</button></div>
      <div class="alert" id="viewAlert" hidden></div><div id="ovBody" class="stack"><div class="muted">加载中…</div></div></div>`;
    const msg = viewAlert();
    document.getElementById('backupNow').addEventListener('click', async () => {
      try {
        const b = await api('POST', '/api/v1/admin/backups');
        msg.ok('备份已创建：' + b.path);
        await renderOverview();
      } catch (err) { msg.err(err); }
    });
    try {
      const ov = await api('GET', '/api/v1/admin/overview');
      const sched = ov.scheduler || {};
      const rs = ov.reminder_stats || {};
      const lastBackup = ov.last_backup;
      const auditRows = (ov.recent_audit || []).map((a) => `<tr>
        <td class="num">${esc(fmtTime(a.created_at))}</td><td>${esc(a.actor_type)}:${esc(a.actor_id || '—')}</td>
        <td class="mono">${esc(a.action)}</td><td>${esc(a.result)}</td><td>${esc(a.reason_code || '—')}</td></tr>`).join('') || '<tr><td colspan="5" class="muted">暂无记录</td></tr>';
      view.querySelector('#ovBody').innerHTML = `
        <div class="grid-cards">
          <div class="card stat"><div class="label">版本</div><div class="value">${esc(ov.version)}</div><div class="sub">projection_epoch ${esc(ov.projection_epoch)}</div></div>
          <div class="card stat"><div class="label">数据库大小</div><div class="value">${esc(fmtBytes(ov.db_size_bytes))}</div><div class="sub mono">${esc((ov.startup || {}).db_path || '')}</div></div>
          <div class="card stat"><div class="label">调度器心跳</div><div class="value">${esc(fmtTime(sched.last_heartbeat))}</div><div class="sub">${sched.last_error ? '错误：' + esc(sched.last_error) : '最近处理 ' + esc(sched.last_count || 0) + ' 个任务'}</div></div>
          <div class="card stat"><div class="label">通知任务</div><div class="value">失败 ${esc(rs.failed || 0)} · 错过 ${esc(rs.missed || 0)}</div><div class="sub">待处理 ${esc(rs.pending || 0)}</div></div>
          <div class="card stat"><div class="label">最近备份</div><div class="value">${lastBackup ? esc(fmtBytes(lastBackup.size)) : '暂无'}</div><div class="sub">${lastBackup ? esc(lastBackup.name) + ' · ' + esc(fmtTime(lastBackup.mod_time)) : '可在设置中配置备份目录与保留数'}</div></div>
        </div>
        <div class="card"><h3>最近审计</h3><div class="table-wrap"><table><thead><tr><th>时间</th><th>操作者</th><th>动作</th><th>结果</th><th>原因码</th></tr></thead><tbody>${auditRows}</tbody></table></div></div>`;
    } catch (err) { msg.err(err); }
  }

  async function renderUsers() {
    const view = document.getElementById('view');
    view.innerHTML = `<div class="stack"><div class="page-head"><div><h2>用户</h2><p>v1 为单 owner 实例，不提供注册、邀请或添加成员。</p></div></div>
      <div class="alert" id="viewAlert" hidden></div><div id="userBody"><div class="muted">加载中…</div></div></div>`;
    const msg = viewAlert();
    try {
      const res = await api('GET', '/api/v1/admin/users');
      const u = (res.users || [])[0];
      if (!u) { view.querySelector('#userBody').innerHTML = '<div class="card muted">未找到 owner</div>'; return; }
      const active = u.status === 'active';
      view.querySelector('#userBody').innerHTML = `<div class="stack">
        <div class="card"><h3>Owner</h3><div class="table-wrap"><table><tbody>
          <tr><th>用户名</th><td>${esc(u.username)}</td></tr>
          <tr><th>邮箱</th><td>${esc(u.email || '—')}</td></tr>
          <tr><th>角色</th><td>owner</td></tr>
          <tr><th>状态</th><td><span class="badge ${active ? 'ok' : 'off'}">${active ? '正常' : '已停用'}</span></td></tr>
          <tr><th>创建时间</th><td class="num">${esc(fmtTime(u.created_at))}</td></tr>
          <tr><th>最近改密</th><td class="num">${esc(fmtTime(u.password_changed_at))}</td></tr>
          <tr><th>停用时间</th><td class="num">${esc(fmtTime(u.disabled_at))}</td></tr>
        </tbody></table></div></div>
        <div class="card"><h3>修改邮箱</h3><form id="emailForm"><div class="form-row"><label>新邮箱<input id="newEmail" type="email" value="${esc(u.email || '')}"></label><button type="submit" class="primary">保存邮箱</button></div></form></div>
        <div class="card"><h3>密码重置</h3><p class="muted">配置 SMTP 时发送 15 分钟重置链接；未配置时仅显示宿主机命令。</p><div class="form-actions"><button id="sendReset">发送重置邮件</button></div><div id="resetOut"></div></div>
        <div class="card danger-zone"><h3>停用账户</h3><p class="muted">立即吊销全部会话与 token，登录被拒绝；仅宿主机 CLI 可重新启用。</p>
          <form id="disableForm" class="form-row"><label>重新输入密码<input id="disablePw" type="password" autocomplete="current-password" required></label><button type="submit" class="danger">停用账户</button></form>
        </div>
        <div class="card danger-zone"><h3>删除账户</h3><p class="muted">删除会清理全部业务数据、设置与账号并返回未初始化状态；历史备份不会自动删除。需输入密码并输入用户名确认。</p>
          <form id="deleteForm" class="form-grid"><label>密码<input id="deletePw" type="password" autocomplete="current-password" required></label><label>输入用户名 <span class="mono">${esc(u.username)}</span><input id="deleteUser" autocomplete="off" required></label></form>
          <div class="form-actions"><button id="deleteBtn" class="danger">永久删除账户</button></div>
        </div>
      </div>`;
      view.querySelector('#emailForm').addEventListener('submit', async (e) => {
        e.preventDefault();
        try {
          await api('PATCH', '/api/v1/admin/users/' + encodeURIComponent(u.id), { email: view.querySelector('#newEmail').value.trim() });
          msg.ok('邮箱已更新。'); await renderUsers();
        } catch (err) { msg.err(err); }
      });
      view.querySelector('#sendReset').addEventListener('click', async () => {
        try {
          const r = await api('POST', '/api/v1/admin/users/' + encodeURIComponent(u.id) + '/send-reset');
          if (r.smtp_configured) msg.ok('重置邮件已发送，' + fmtTime(r.expires_at) + ' 过期。');
          else msg.warn('未配置 SMTP：请在宿主机执行 ' + r.cli_hint);
        } catch (err) { msg.err(err); }
      });
      view.querySelector('#disableForm').addEventListener('submit', async (e) => {
        e.preventDefault();
        if (!confirm('确认停用唯一 owner 账户？')) return;
        try {
          const r = await api('POST', '/api/v1/admin/users/' + encodeURIComponent(u.id) + '/disable', { password: view.querySelector('#disablePw').value });
          msg.warn('账户已停用。宿主机执行：' + r.enable_hint);
          state.user = null; state.csrf = ''; navigate('/admin/login', true);
        } catch (err) { msg.err(err); }
      });
      view.querySelector('#deleteBtn').addEventListener('click', async () => {
        if (!confirm('确认永久删除账户及其全部数据？此操作不可恢复。')) return;
        try {
          const r = await api('DELETE', '/api/v1/admin/users/' + encodeURIComponent(u.id), {
            password: view.querySelector('#deletePw').value,
            username: view.querySelector('#deleteUser').value.trim(),
          });
          state.initialized = false; state.user = null; state.csrf = '';
          alert('账户已删除，实例回到未初始化状态。新 setup token 写入：' + r.setup_token_file);
          navigate('/admin/setup', true);
        } catch (err) { msg.err(err); }
      });
    } catch (err) { msg.err(err); }
  }

  async function renderSessions() {
    const view = document.getElementById('view');
    view.innerHTML = `<div class="stack"><div class="page-head"><div><h2>会话与令牌</h2><p>全部登录会话与 API token；吊销立即生效。</p></div><button id="reloadSessions">刷新</button></div>
      <div class="alert" id="viewAlert" hidden></div>
      <div class="card"><div class="form-row">
        <label>会话状态<select id="sessStatus"><option value="">全部</option><option value="active">有效</option><option value="expired">已过期</option><option value="revoked">已吊销</option></select></label>
        <label>客户端<select id="sessClient"><option value="">全部</option><option value="web">web</option><option value="ios">ios</option><option value="macos">macos</option></select></label>
        <button id="applyFilter">筛选</button><button id="revokeOthers">退出其他设备</button>
      </div></div>
      <div class="card"><h3>登录会话</h3><div class="table-wrap"><table><thead><tr><th>客户端</th><th>设备</th><th>IP</th><th>创建</th><th>最近活跃</th><th>到期</th><th>状态</th><th>操作</th></tr></thead><tbody id="sessBody"><tr><td colspan="8" class="muted">加载中…</td></tr></tbody></table></div></div>
      <div class="card"><h3>API token</h3><div class="table-wrap"><table><thead><tr><th>名称</th><th>前缀</th><th>范围</th><th>创建</th><th>最近使用</th><th>到期</th><th>状态</th><th>操作</th></tr></thead><tbody id="tokBody"><tr><td colspan="8" class="muted">加载中…</td></tr></tbody></table></div></div>
    </div>`;
    const msg = viewAlert();
    const load = async () => {
      try {
        const q = new URLSearchParams();
        const st = view.querySelector('#sessStatus').value;
        const cl = view.querySelector('#sessClient').value;
        if (st) q.set('status', st);
        if (cl) q.set('client_kind', cl);
        const [sres, tres] = await Promise.all([
          api('GET', '/api/v1/admin/sessions' + (q.toString() ? '?' + q.toString() : '')),
          api('GET', '/api/v1/admin/tokens'),
        ]);
        const now = Date.now();
        const sessions = sres.sessions || [];
        view.querySelector('#sessBody').innerHTML = sessions.length ? sessions.map((s) => {
          const revoked = !!s.revoked_at;
          const expired = !revoked && new Date(s.expires_at).getTime() <= now;
          const active = !revoked && !expired;
          const badge = revoked ? '<span class="badge off">已吊销</span>' : expired ? '<span class="badge warn">已过期</span>' : '<span class="badge ok">有效</span>';
          return `<tr>
            <td>${esc(s.client_kind)}${s.current ? ' <span class="badge">当前</span>' : ''}</td>
            <td class="wrap">${esc(s.device_name || '—')}<div class="muted">${esc((s.user_agent || '').slice(0, 70))}</div></td>
            <td class="mono">${esc(s.ip || '—')}</td>
            <td class="num">${esc(fmtTime(s.created_at))}</td>
            <td class="num">${esc(fmtTime(s.last_seen_at))}</td>
            <td class="num">${esc(fmtTime(s.expires_at))}</td>
            <td>${badge}</td>
            <td>${active ? `<button type="button" class="small danger" data-revoke-session="${esc(s.id)}">吊销</button>` : '—'}</td>
          </tr>`;
        }).join('') : '<tr><td colspan="8" class="muted">暂无会话</td></tr>';
        const tokens = tres.tokens || [];
        view.querySelector('#tokBody').innerHTML = tokens.length ? tokens.map((t) => {
          const revoked = !!t.revoked_at;
          const expired = !revoked && t.expires_at && new Date(t.expires_at).getTime() <= now;
          const active = !revoked && !expired;
          const badge = revoked ? '<span class="badge off">已吊销</span>' : expired ? '<span class="badge warn">已过期</span>' : '<span class="badge ok">有效</span>';
          return `<tr>
            <td>${esc(t.name)}</td><td class="mono">${esc(t.token_prefix)}…</td><td>${esc(t.scopes)}</td>
            <td class="num">${esc(fmtTime(t.created_at))}</td><td class="num">${esc(fmtTime(t.last_seen_at))}</td>
            <td class="num">${esc(fmtTime(t.expires_at))}</td><td>${badge}</td>
            <td>${active ? `<button type="button" class="small danger" data-revoke-token="${esc(t.id)}">吊销</button>` : '—'}</td>
          </tr>`;
        }).join('') : '<tr><td colspan="8" class="muted">暂无 token</td></tr>';
      } catch (err) { msg.err(err); }
    };
    view.querySelector('#reloadSessions').addEventListener('click', load);
    view.querySelector('#applyFilter').addEventListener('click', load);
    view.querySelector('#revokeOthers').addEventListener('click', async () => {
      if (!confirm('确认退出其他设备（吊销除当前会话外的全部会话）？')) return;
      try { await api('POST', '/api/v1/admin/sessions/revoke-others'); msg.ok('已吊销其他会话。'); await load(); }
      catch (err) { msg.err(err); }
    });
    view.onclick = async (e) => {
      const sb = e.target.closest('button[data-revoke-session]');
      const tb = e.target.closest('button[data-revoke-token]');
      if (!sb && !tb) return;
      try {
        if (sb) {
          if (!confirm('确认吊销该会话？')) return;
          const isCurrent = state.session && state.session.id === sb.dataset.revokeSession;
          await api('DELETE', '/api/v1/admin/sessions/' + encodeURIComponent(sb.dataset.revokeSession));
          if (isCurrent) { state.user = null; state.csrf = ''; navigate('/admin/login', true); return; }
          msg.ok('会话已吊销。');
        } else {
          if (!confirm('确认吊销该 API token？')) return;
          await api('DELETE', '/api/v1/admin/tokens/' + encodeURIComponent(tb.dataset.revokeToken));
          msg.ok('token 已吊销。');
        }
        await load();
      } catch (err) { msg.err(err); }
    };
    await load();
  }

  async function renderSettings() {
    const view = document.getElementById('view');
    view.innerHTML = `<div class="stack"><div class="page-head"><div><h2>设置</h2><p>运行时设置（SMTP、Bark 默认地址、重置基础 URL、备份目录/保留数）与只读启动配置。</p></div></div>
      <div class="alert" id="viewAlert" hidden></div><div id="setBody"><div class="muted">加载中…</div></div></div>`;
    const msg = viewAlert();
    let s;
    try { s = await api('GET', '/api/v1/admin/settings'); }
    catch (err) { msg.err(err); return; }
    const st = s.startup || {};
    view.querySelector('#setBody').innerHTML = `<form class="stack form-narrow" id="settingsForm">
      <div class="card stack"><h3>实例与导出</h3>
        <label>重置链接基础 URL（base_url）<input name="base_url" type="url" value="${esc(s.instance.base_url)}" required></label>
      </div>
      <div class="card stack"><h3>SMTP 邮件通道</h3>
        <div class="form-grid">
          <label>主机<input name="smtp_host" value="${esc(s.smtp.host)}"></label>
          <label>端口<input name="smtp_port" type="number" min="1" max="65535" value="${esc(s.smtp.port)}"></label>
          <label>TLS<select name="smtp_tls">
            <option value="starttls" ${s.smtp.tls_mode === 'starttls' ? 'selected' : ''}>STARTTLS</option>
            <option value="tls" ${s.smtp.tls_mode === 'tls' ? 'selected' : ''}>TLS</option>
            <option value="none" ${s.smtp.tls_mode === 'none' ? 'selected' : ''}>none</option>
          </select></label>
          <label>用户名<input name="smtp_username" value="${esc(s.smtp.username)}" autocomplete="off"></label>
          <label>密码<input name="smtp_password" type="password" placeholder="${s.smtp.password_set ? '已设置，留空保持不变' : '未设置'}" autocomplete="new-password"></label>
          <label>发件人地址<input name="smtp_from_address" value="${esc(s.smtp.from_address)}"></label>
          <label>发件人名称<input name="smtp_from_name" value="${esc(s.smtp.from_name)}"></label>
        </div>
        <label class="check"><input type="checkbox" name="smtp_enabled" ${s.smtp.enabled ? 'checked' : ''}> 启用 SMTP</label>
        <label class="check"><input type="checkbox" name="smtp_clear"> 清除已保存的 SMTP 密码</label>
        <div class="form-row"><label>测试收件人（可选）<input id="testSmtpTo" type="email" placeholder="默认使用通知邮箱"></label><button type="button" id="testSmtp">测试 SMTP</button></div>
      </div>
      <div class="card stack"><h3>Bark 默认策略</h3>
        <label>默认 Bark 服务地址<input name="bark_default" type="url" value="${esc(s.bark.default_server_url)}"></label>
        <div class="form-actions"><button type="button" id="testBark">测试 Bark（首个启用设备）</button></div>
      </div>
      <div class="card stack"><h3>备份</h3>
        <div class="form-grid">
          <label>备份目录<input name="backup_dir" value="${esc(s.backup.dir)}"></label>
          <label>保留份数<input name="backup_retention" type="number" min="1" max="365" value="${esc(s.backup.retention)}"></label>
        </div>
      </div>
      <div class="form-actions"><button type="submit" class="primary">保存设置</button><button type="button" id="reloadSettings">重新加载</button></div>
      <div class="card"><h3>启动配置（只读）</h3><div class="table-wrap"><table><tbody>
        <tr><th>监听地址</th><td class="mono">${esc(st.listen_addr || '—')}</td></tr>
        <tr><th>数据目录</th><td class="mono">${esc(st.data_dir || '—')}</td></tr>
        <tr><th>数据库</th><td class="mono">${esc(st.db_path || '—')}</td></tr>
        <tr><th>管理后台</th><td class="mono">${esc(st.admin_path || '/admin')}</td></tr>
      </tbody></table></div></div>
    </form>`;
    view.querySelector('#reloadSettings').addEventListener('click', renderSettings);
    view.querySelector('#testSmtp').addEventListener('click', async () => {
      try {
        await api('POST', '/api/v1/admin/settings/test-smtp', { to: view.querySelector('#testSmtpTo').value.trim() });
        msg.ok('测试邮件已发送。');
      } catch (err) { msg.err(err); }
    });
    view.querySelector('#testBark').addEventListener('click', async () => {
      try { await api('POST', '/api/v1/admin/settings/test-bark', {}); msg.ok('Bark 测试已发送。'); }
      catch (err) { msg.err(err); }
    });
    view.querySelector('#settingsForm').addEventListener('submit', async (e) => {
      e.preventDefault();
      const fd = new FormData(e.target);
      const payload = {
        instance: { base_url: String(fd.get('base_url') || '') },
        smtp: {
          host: String(fd.get('smtp_host') || ''),
          port: Number(fd.get('smtp_port') || 587),
          tls_mode: String(fd.get('smtp_tls') || 'starttls'),
          username: String(fd.get('smtp_username') || ''),
          password: String(fd.get('smtp_password') || ''),
          clear_password: !!fd.get('smtp_clear'),
          from_address: String(fd.get('smtp_from_address') || ''),
          from_name: String(fd.get('smtp_from_name') || ''),
          enabled: !!fd.get('smtp_enabled'),
        },
        bark: { default_server_url: String(fd.get('bark_default') || '') },
        backup: { dir: String(fd.get('backup_dir') || ''), retention: Number(fd.get('backup_retention') || 7) },
      };
      const btn = e.target.querySelector('button[type=submit]');
      btn.disabled = true;
      try {
        await api('PUT', '/api/v1/admin/settings', payload);
        await renderSettings();
        setAlert(document.getElementById('viewAlert'), '设置已保存。', 'ok');
      } catch (err) { msg.err(err); }
      finally { btn.disabled = false; }
    });
  }

  async function renderAudit() {
    const view = document.getElementById('view');
    view.innerHTML = `<div class="stack"><div class="page-head"><div><h2>审计</h2><p>默认保留 180 天；detail 截断并脱敏，不含正文与密钥。</p></div>
      <div class="row"><button id="exportCsv">导出 CSV</button><button id="exportJson">导出 JSON</button></div></div>
      <div class="alert" id="viewAlert" hidden></div>
      <div class="card"><div class="form-row">
        <label>动作<input id="auditAction" placeholder="如 auth.login"></label>
        <label>结果<select id="auditResult"><option value="">全部</option><option value="success">success</option><option value="failure">failure</option><option value="denied">denied</option></select></label>
        <label>操作者 ID<input id="auditActor" placeholder="usr_ / tok_"></label>
        <button id="auditSearch">筛选</button>
      </div></div>
      <div class="card"><div class="table-wrap"><table><thead><tr><th>时间</th><th>操作者</th><th>动作</th><th>对象</th><th>结果</th><th>原因码</th><th>IP</th><th>详情</th></tr></thead><tbody id="auditBody"><tr><td colspan="8" class="muted">加载中…</td></tr></tbody></table></div>
      <div class="form-actions"><button id="auditMore" hidden>加载更早</button></div></div></div>`;
    const msg = viewAlert();
    let logs = [], nextBefore = 0;
    const filterQuery = () => {
      const q = new URLSearchParams();
      const action = view.querySelector('#auditAction').value.trim();
      const result = view.querySelector('#auditResult').value;
      const actor = view.querySelector('#auditActor').value.trim();
      if (action) q.set('action', action);
      if (result) q.set('result', result);
      if (actor) q.set('actor_id', actor);
      return q;
    };
    const renderRows = () => {
      const body = view.querySelector('#auditBody');
      const more = view.querySelector('#auditMore');
      if (!logs.length) { body.innerHTML = '<tr><td colspan="8" class="muted">暂无记录</td></tr>'; more.hidden = true; return; }
      body.innerHTML = logs.map((l) => `<tr>
        <td class="num">${esc(fmtTime(l.created_at))}</td>
        <td class="mono">${esc(l.actor_type)}:${esc(l.actor_id || '—')}</td>
        <td class="mono">${esc(l.action)}</td>
        <td class="wrap">${esc((l.target_type || '—') + (l.target_id ? ':' + l.target_id : ''))}</td>
        <td><span class="badge ${l.result === 'success' ? 'ok' : l.result === 'denied' ? 'off' : 'warn'}">${esc(l.result)}</span></td>
        <td class="mono">${esc(l.reason_code || '—')}</td>
        <td class="mono">${esc(l.ip || '—')}</td>
        <td class="wrap">${esc(l.detail || '—')}</td>
      </tr>`).join('');
      more.hidden = !nextBefore;
    };
    const load = async (append) => {
      try {
        const q = filterQuery();
        q.set('limit', '50');
        if (append && nextBefore) q.set('before_id', String(nextBefore));
        const res = await api('GET', '/api/v1/admin/audit?' + q.toString());
        const page = res.logs || [];
        logs = append ? logs.concat(page) : page;
        nextBefore = res.next_before_id || 0;
        renderRows();
      } catch (err) { msg.err(err); }
    };
    view.querySelector('#auditSearch').addEventListener('click', () => { msg.clear(); load(false); });
    view.querySelector('#auditMore').addEventListener('click', () => load(true));
    view.querySelector('#exportCsv').addEventListener('click', () => {
      const q = filterQuery(); q.set('format', 'csv');
      window.location = '/api/v1/admin/audit/export?' + q.toString();
    });
    view.querySelector('#exportJson').addEventListener('click', () => {
      const q = filterQuery(); q.set('format', 'json');
      window.location = '/api/v1/admin/audit/export?' + q.toString();
    });
    await load(false);
  }

  window.addEventListener('popstate', () => renderRoute());
  init();
})();
