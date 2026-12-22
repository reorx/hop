// hop 网页原型的假数据和交互。正式实现由服务器渲染页面，这份代码不进产品，
// 只用来看每种情况长什么样、写什么字。时间是从 12 月 16 日 0 点起的小时数。
{
  const $ = (s) => document.querySelector(s);
  const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => '&#' + c.charCodeAt(0) + ';');
  const NOW = 159,
    DAY0 = 16,
    HOST = 'hop.example.com';

  // ---- 时间 ----
  const pad = (n) => String(n).padStart(2, '0');
  const clock = (h) => {
    const m = Math.round((((h % 24) + 24) % 24) * 60);
    return pad((m / 60) | 0) + ':' + pad(m % 60);
  };
  const dateOf = (d) => new Date(Date.UTC(2026, 11, DAY0 + d)).toISOString().slice(0, 10);
  const dayName = (d) => (d === 6 ? '今天' : d === 5 ? '昨天' : dateOf(d));
  const when = (h) => dayName(Math.floor(h / 24)) + ' ' + clock(h);
  const span = (h) => {
    const m = Math.round(h * 60),
      hh = (m / 60) | 0,
      d = (hh / 24) | 0;
    if (m < 60) return m < 1 ? '不到 1 分钟' : `${m} 分钟`;
    if (d) return hh % 24 ? `${d} 天 ${hh % 24} 小时` : `${d} 天`;
    return m % 60 ? `${hh} 小时 ${m % 60} 分` : `${hh} 小时`;
  };

  // ---- 示例数据 ----
  const nightly = [...Array(7).keys()].map((d) => [d * 24 + 7.22, Math.min(d * 24 + 22.17, NOW)]);
  const seedMachines = () => [
    {
      n: 'vendor-a',
      g: '供应商',
      s: 'up',
      since: 151.22,
      note: '机房每晚断电，早上恢复',
      user: 'root',
      on: nightly,
      bad: [],
      logins: [['alice', 158.03]],
      until: '2027-03-31',
      os: 'openEuler 22.03，aarch64',
      host: 'edge-node-01',
      ip: '203.0.113.17',
      at: '2026-11-08',
      check: 3,
    },
    {
      n: 'vendor-b',
      g: '供应商',
      s: 'wait',
      since: 158.85,
      note: '',
      user: 'root',
      until: '2027-01-31',
      os: 'Debian 12，x86_64',
      host: 'edge-node-02',
      ip: '203.0.113.24',
      code: 'K7QF2MXA9DTET4VN',
    },
    {
      n: 'vendor-c',
      g: '供应商',
      s: 'inv',
      since: 154.3,
      note: '等对方的运维下周一处理',
      user: 'root',
      until: '',
      due: '明天 10:18',
    },
    {
      n: 'relay-1',
      g: '现场',
      s: 'up',
      since: -376,
      sinceText: '2026-11-30 09:12',
      note: '中继服务器',
      user: 'ubuntu',
      on: [[0, NOW]],
      bad: [],
      logins: [],
      until: '',
      os: 'Ubuntu 24.04，x86_64',
      host: 'relay-1',
      ip: '198.51.100.8',
      at: '2026-11-30',
      check: 6,
    },
    {
      n: 'ctrl-0',
      g: '现场',
      s: 'mute',
      since: 156.5,
      note: '东门控制器',
      user: 'root',
      on: [[0, NOW]],
      bad: [
        [61, 63.5],
        [156.5, NOW],
      ],
      logins: [],
      until: '',
      os: 'Debian 12，aarch64',
      host: 'ctrl-0',
      ip: '198.51.100.21',
      at: '2026-12-02',
      check: 1,
    },
    {
      n: 'ctrl-1',
      g: '现场',
      s: 'off',
      since: 133.68,
      note: '西门控制器',
      user: 'root',
      on: [[0, 133.68]],
      bad: [],
      logins: [],
      until: '',
      os: 'Debian 12，aarch64',
      host: 'ctrl-1',
      ip: '198.51.100.22',
      at: '2026-12-02',
    },
    { n: 'ctrl-2', g: '现场', s: 'inv', since: 108, note: '', user: 'root', until: '', due: '' },
    {
      n: 'web-1',
      g: '自有服务器',
      s: 'up',
      since: 153.2,
      note: '应用服务器',
      user: 'root',
      on: [
        [0, 152.9],
        [153.2, NOW],
      ],
      bad: [],
      logins: [],
      until: '',
      os: 'AlmaLinux 9，x86_64',
      host: 'web-1',
      ip: '192.0.2.31',
      at: '2026-10-19',
      check: 4,
      badkey: true,
    },
    {
      n: 'web-2',
      g: '自有服务器',
      s: 'mute',
      refused: true,
      since: 158.87,
      note: '应用服务器，备用',
      user: 'root',
      on: [[0, NOW]],
      bad: [[158.87, NOW]],
      logins: [],
      until: '',
      os: 'Debian 13，x86_64',
      host: 'web-2',
      ip: '192.0.2.32',
      at: '2026-10-19',
      check: 2,
    },
    {
      n: 'db-1',
      g: '自有服务器',
      s: 'up',
      since: 61.6,
      note: '数据库',
      user: 'root',
      on: [
        [34, 61],
        [61.6, NOW],
      ],
      bad: [],
      from: 34,
      logins: [
        ['bob', 157.4],
        ['alice', 158.7],
      ],
      until: '2026-12-31',
      soon: '9 天后到期',
      os: 'AlmaLinux 9，x86_64',
      host: 'db-1',
      ip: '192.0.2.40',
      at: '2026-12-17',
      check: 8,
    },
    { n: 'old-nas', g: '自有服务器', s: 'dead', since: 82.5, note: '已经退役', user: 'root', why: 'alice 手动吊销' },
    { n: 'trial-1', g: '供应商', s: 'dead', since: 72, note: '', user: 'root', why: '到期，自动吊销' },
  ];
  const seedPeople = () => [
    {
      n: 'alice',
      at: '2026-10-19',
      keys: [
        ['ED25519', 'SHA256:q3Vd…8kXo', 'alice@laptop', '正在使用'],
        ['ED25519', 'SHA256:Zt1w…mP4c', 'alice@desktop', '2026-12-19 18:20'],
      ],
    },
    { n: 'bob', at: '2026-11-02', keys: [['ED25519', 'SHA256:7hGa…Lr2E', 'bob@work', '今天 13:24']] },
    { n: '王工', at: '2026-12-02', keys: [['RSA 4096', 'SHA256:Nc9y…Ub0s', '', '2026-12-18 10:33']] },
  ];
  const seedLog = () => [
    [158.87, 'sshd_down', 'web-2', '', { refused: true }],
    [158.85, 'enrolled', 'vendor-b'],
    [158.7, 'login', 'db-1', 'alice'],
    [158.03, 'login', 'vendor-a', 'alice'],
    [157.4, 'login', 'db-1', 'bob'],
    [157, 'web_login', '', 'alice'],
    [156.5, 'sshd_down', 'ctrl-0'],
    [155.77, 'logout', 'relay-1', '王工', { d: 1.2 }],
    [154.3, 'invited', 'vendor-c', 'bob'],
    [153.25, 'host_key_changed', 'web-1'],
    [153.2, 'online', 'web-1', '', { ip: '192.0.2.31' }],
    [152.9, 'offline', 'web-1', '', { r: 'timeout' }],
    [151.22, 'online', 'vendor-a', '', { ip: '203.0.113.17' }],
    [142.17, 'offline', 'vendor-a', '', { r: 'timeout' }],
    [134.1, 'updated', 'ctrl-1', 'alice', { t: '备注改为“西门控制器”' }],
    [133.68, 'offline', 'ctrl-1', '', { r: 'timeout' }],
    [127.22, 'online', 'vendor-a', '', { ip: '203.0.113.17' }],
    [118.17, 'offline', 'vendor-a', '', { r: 'timeout' }],
    [108, 'invited', 'ctrl-2', 'alice'],
    [82.5, 'revoked', 'old-nas', 'alice'],
    [72, 'expired', 'trial-1'],
    [63.5, 'sshd_up', 'ctrl-0'],
    [61.6, 'online', 'db-1', '', { ip: '192.0.2.40' }],
    [61, 'offline', 'db-1'],
    [61, 'sshd_down', 'ctrl-0'],
    [57.1, 'key_reused', 'relay-1'],
    [34, 'confirmed', 'db-1', 'alice'],
    [33.8, 'code_mismatch', 'db-1', 'alice'],
    [10.2, 'person_key_added', '', 'alice', { p: 'alice' }],
    [1.02, 'online', 'relay-1', '', { ip: '198.51.100.8' }],
    [1.01, 'started', '', '', { v: '0.1.0' }],
    [1, 'offline', 'relay-1', '', { r: 'server_stop' }],
    [1, 'stopped'],
    [-1382, 'person_added', '', '', { p: 'alice' }],
    [-1382.2, 'started', '', '', { v: '0.1.0' }],
  ];
  // 和 internal/text 的 Event 一字不差，只有 web_login 是第 2 期新加的
  const REASON = { timeout: '，机器没有回应', replaced: '，机器重新连了一次', server_stop: '，hop 停止运行' };
  const SENTENCE = {
    invited: (e) => `${e.p} 生成了接入命令`,
    enrolled: () => '机器执行了接入命令，等你确认',
    code_mismatch: (e) => `${e.p} 填的核对码对不上，没有放行`,
    confirmed: (e) => `${e.p} 核对通过，允许接入`,
    refused: (e) => `${e.p} 拒绝了这次接入`,
    updated: (e) => `${e.p} 修改了资料：${e.d.t}`,
    revoked: (e) => `${e.p} 吊销了这台机器`,
    expired: () => '到期，自动吊销',
    online: (e) => `连上 hop，来自 ${e.d.ip}`,
    offline: (e) => '断开' + (REASON[e.d.r] || ''),
    sshd_down: (e) => (e.d.refused ? '短时间内多次登录失败，机器暂时拒绝登录' : '登录服务没响应'),
    sshd_up: () => '登录服务恢复',
    host_key_changed: () => '主机密钥和接入时不同',
    key_reused: () => '另一处用同一把密钥连接，已拒绝',
    login: (e) => `${e.p} 开始登录`,
    logout: (e) => `${e.p} 结束登录，用时 ${span(e.d.d)}`,
    kicked: (e) => `${e.p} 断开了 ${e.d.c} 个登录`,
    person_added: (e) => `${e.p ? e.p + ' ' : '在服务器上'}加入了 ${e.d.p}`,
    person_key_added: (e) => `${e.p ? e.p + ' ' : '在服务器上'}给 ${e.d.p} 加了一把公钥`,
    person_removed: (e) => `${e.p} 移除了 ${e.d.p}`,
    web_login: (e) => `${e.p} 登录了网页`,
    started: (e) => `hop 开始运行，版本 ${e.d.v}`,
    stopped: () => 'hop 停止运行',
  };
  const KINDS = {
    全部: null,
    登录: ['login', 'logout', 'kicked', 'web_login'],
    上下线: ['online', 'offline', 'sshd_down', 'sshd_up', 'host_key_changed', 'key_reused'],
    接入和吊销: ['invited', 'enrolled', 'code_mismatch', 'confirmed', 'refused', 'updated', 'revoked', 'expired'],
    人员: ['person_added', 'person_key_added', 'person_removed'],
    'hop 启动和停止': ['started', 'stopped'],
  };
  const sentence = ([at, k, m, p, d]) => SENTENCE[k]({ p: p || '', d: d || {}, m });

  // ---- 状态 ----
  const SCENES = {
    daily: '平时',
    empty: '一台机器都没有',
    login: '没有登录',
    used: '登录链接失效',
    expired: '用着用着登录过期',
    down: '网页和 hop 断开',
    fail: '操作失败',
  };
  const seed = (scene = 'daily') => ({
    scene,
    page: 'm',
    open: false,
    sel: 'vendor-b',
    q: '',
    pick: 'use',
    mode: '',
    ask: '',
    err: {},
    done: '',
    typed: '',
    busy: '',
    form: { n: '', g: '', u: '', user: '', note: '' },
    fresh: {},
    person: { n: '', k: '' },
    added: null,
    removed: null,
    f: { t: '7', m: '', k: '全部' },
    ms: scene === 'empty' ? [] : seedMachines(),
    ps: scene === 'empty' ? seedPeople().slice(0, 1) : seedPeople(),
    ev: scene === 'empty' ? [] : seedLog(),
  });
  let S = seed();
  const cur = () => S.ms.find((x) => x.n === S.sel);
  const log = (k, m, p, d) => S.ev.unshift([NOW, k, m, p, d]);
  const stateOf = (x) => {
    if (x.s === 'inv' && !x.due) return '接入命令已过期';
    if (x.s === 'off' && x.never) return '已放行，等它连上来';
    if (x.s === 'mute' && x.refused) return '暂时拒绝登录';
    return {
      up: '可以登录',
      conn: '刚连上，正在检查',
      mute: '登录服务没响应',
      off: '离线',
      wait: '等你确认',
      inv: '等机器执行命令',
      dead: '已吊销',
    }[x.s];
  };
  const sinceOf = (x) => x.sinceText || when(x.since);
  const timeOf = (x) =>
    ({
      up: `${sinceOf(x)} 起`,
      mute: `${sinceOf(x)} 起`,
      off: `${sinceOf(x)} 起`,
      wait: `${sinceOf(x)} 登记`,
      inv: x.due ? `${x.due} 前有效` : '',
      dead: sinceOf(x),
      conn: '',
    })[x.s];
  const sshTo = (x) => (x.user === 'root' ? '' : x.user + '@') + x.n + '.hop';

  // ---- 小部件 ----
  const cmd = (c, o = {}) =>
    `<div class="cmd${o.big ? ' big' : ''}"><code>${esc(c)}</code><button data-do="copy" data-arg="${esc(c)}">复制</button></div>`;
  // 要到别处执行的命令，都写明在哪里执行
  const run = (where, c, o) => `<div class="run"><b>${where}</b>${cmd(c, o)}</div>`;
  const MINE = '在你自己的电脑上执行',
    THEIRS = '在机器上用 root 执行';
  const same = (c) => `<p class="dim">命令行里是 <code>${esc(c)}</code></p>`;
  const fail = (k) => (S.err[k] ? `<p class="err" role="alert">${S.err[k]}</p>` : '');
  const bad = (k) => (S.err[k] ? ' aria-invalid="true"' : '');

  // 一段时间里的在线条：先画整段在线，再把断开和没响应盖上去，短的也至少看得见 2 像素
  const segments = (x, from, to) => {
    const out = [],
      put = (a, b, c) => {
        a = Math.max(a, from);
        b = Math.min(b, to);
        if (b > a) out.push({ a, b, c });
      };
    const start = x.from ?? 0;
    let at = start;
    if (start > from) put(from, start, 'void');
    for (const [a, b] of x.on) {
      put(at, a, 'gone');
      put(a, b, 'on');
      at = b;
    }
    put(at, NOW, 'gone');
    for (const [a, b] of x.bad) put(a, b, 'bad');
    if (to > NOW) put(NOW, to, 'void');
    return out;
  };
  const NAME = { on: '连着', gone: '离线', bad: '连着，但登录不了' };
  const strip = (x, from, to, tips) =>
    `<span class="strip" role="img" aria-label="${esc(outages(x).text)}">` +
    segments(x, from, to)
      .map(
        (s) =>
          `<i class="${s.c}" style="${s.b === to ? 'right:0' : `left:${((s.a - from) / (to - from)) * 100}%`};width:${((s.b - s.a) / (to - from)) * 100}%"${tips && NAME[s.c] ? ` data-tip="${NAME[s.c]}|${tipOf(x, s)}"` : ''}></i>`,
      )
      .join('') +
    '</span>';
  const whole = (x, s) => segments({ ...x }, 0, NOW).find((t) => t.c === s.c && t.a <= s.a && t.b >= s.b) || s;
  const tipOf = (x, s) => {
    const t = whole(x, s);
    return `${t.a <= 0 ? '更早' : when(t.a)} 到 ${t.b >= NOW ? '现在' : when(t.b)}${t.a > 0 ? '，' + span(t.b - t.a) : ''}`;
  };
  const outages = (x) => {
    const all = segments(x, 0, NOW),
      gone = all.filter((s) => s.c === 'gone'),
      mute = all.filter((s) => s.c === 'bad');
    const long = Math.max(0, ...gone.map((s) => s.b - s.a));
    const t = [gone.length ? `断开过 ${gone.length} 次，最长 ${span(long)}` : '没有断开过'];
    if (mute.length) t.push(`连着但登录不了 ${mute.length} 次`);
    return { text: t.join('；'), list: [...gone, ...mute].sort((a, b) => b.a - a.a) };
  };
  const week = (x) => {
    const o = outages(x),
      days = '日一二三四五六';
    return `<div class="week">${[...Array(7).keys()].filter((d) => (d + 1) * 24 > (x.from ?? 0)).map((d) => `<span>${d === 6 ? '今天' : `${DAY0 + d} 日 周${days[(3 + d) % 7]}`}</span>${strip(x, d * 24, d * 24 + 24, true)}`).join('')}
    <span></span><div class="hours">${[0, 6, 12, 18, 24].map((h) => `<span style="left:${(h / 24) * 100}%">${h} 点</span>`).join('')}</div></div>
    <div class="key"><span style="--k:var(--ink)">连着</span><span style="--k:var(--track)">离线</span>${x.bad.length ? '<span style="--k:var(--red)">连着，但登录不了</span>' : ''}</div>
    ${o.list.length ? `<details class="dim" style="margin-top:8px"><summary>${o.text}</summary><ul class="plain">${o.list.map((s) => `<li>${when(s.a)} 到 ${s.b >= NOW ? '现在' : when(s.b)}，${NAME[s.c]} ${span(s.b - s.a)}</li>`).join('')}</ul></details>` : `<p class="dim">${o.text}</p>`}`;
  };

  // ---- 机器列表 ----
  const isUp = (x) => x.s === 'up';
  const PICKS = {
    use: ['在用', (x) => x.s !== 'dead'],
    up: ['能登录', isUp],
    no: ['不能登录', (x) => x.s !== 'dead' && !isUp(x)],
    dead: ['已吊销', (x) => x.s === 'dead'],
  };
  const row = (x) => {
    const extra = [
      x.logins?.length ? x.logins.map((l) => l[0]).join('、') + ' 在登录' : '',
      x.soon && x.s !== 'dead' ? x.soon : '',
    ]
      .filter(Boolean)
      .join('，');
    return `<a class="row cols" href="#" data-do="sel" data-arg="${esc(x.n)}" aria-current="${S.mode !== 'new' && x.n === S.sel}">
    <span><b><i class="dot ${x.s}"></i>${esc(x.n)}</b><small class="one">${esc(x.note || x.os || '没有备注')}</small></span>
    <span>${x.on ? strip(x, 0, NOW) : ''}<small>${stateOf(x)}${timeOf(x) ? '，' + timeOf(x) : ''}</small>${x.badkey && x.s !== 'dead' ? '<small><em>主机密钥和接入时不同</em></small>' : ''}${extra ? `<small>${esc(extra)}</small>` : ''}</span></a>`;
  };
  const rows = () => {
    const q = S.q.trim().toLowerCase(),
      hit = S.ms.filter(
        (x) => PICKS[S.pick][1](x) && (!q || [x.n, x.note, x.host, x.g].join(' ').toLowerCase().includes(q)),
      );
    if (!hit.length)
      return `<p class="none">${q ? `没有找到“${esc(S.q.trim())}”。可以按名字、备注、主机名或分组查找。` : `没有${PICKS[S.pick][0]}的机器。`}</p>`;
    const wait = hit.filter((x) => x.s === 'wait'),
      rest = hit.filter((x) => x.s !== 'wait');
    const groups = [...new Set(rest.map((x) => x.g))].sort((a, b) => !a - !b);
    const axis = rest.some((x) => x.on)
      ? `<div class="axis cols"><div>${[0, 2, 4, 6].map((d) => `<span style="left:${((d * 24) / NOW) * 100}%">${d === 6 ? '今天' : DAY0 + d + ' 日'}</span>`).join('')}</div></div>`
      : '';
    return (
      (wait.length ? `<p class="grp">等你确认</p>${wait.map(row).join('')}` : '') +
      axis +
      groups
        .map(
          (g) =>
            `<p class="grp">${esc(g || '没有分组')}</p>${rest
              .filter((x) => x.g === g)
              .map(row)
              .join('')}`,
        )
        .join('')
    );
  };
  const list =
    () => `<div class="list"><div class="tools"><input id="q" type="search" value="${esc(S.q)}" placeholder="查找机器" aria-label="按名字、备注、主机名或分组查找机器"><a class="btn pri" href="#" data-do="new">接入新机器</a></div>
  <div class="pick">${Object.entries(PICKS)
    .map(
      ([k, [t, f]]) =>
        `<a href="#" data-do="pick" data-arg="${k}" aria-current="${S.pick === k}">${t} ${S.ms.filter(f).length}</a>`,
    )
    .join('')}</div>
  <div id="rows">${rows()}</div></div>`;

  // ---- 机器详情 ----
  const groupsOf = () => [...new Set(S.ms.map((x) => x.g).filter(Boolean))];
  const groupField = (v) =>
    `<label>分组<small>可以选已有的，也可以写一个新的</small><input data-form="g" list="groups" value="${esc(v)}" autocomplete="off"${bad('g')}><datalist id="groups">${groupsOf()
      .map((g) => `<option>${esc(g)}</option>`)
      .join('')}</datalist></label>${fail('g')}`;
  const untilField = (v) =>
    `<label>到期日<small>当天结束时自动吊销。不填就一直有效</small><input data-form="u" type="date" min="2026-12-22" value="${esc(v)}"${bad('u')}></label>${fail('u')}`;
  const noteField = (v) => `<label>备注<input data-form="note" value="${esc(v)}" autocomplete="off"></label>`;
  const inviteLine = (f) =>
    `ssh hop invite ${f.n.trim().toLowerCase() || '名字'}` +
    (f.g ? ` --group ${f.g}` : '') +
    (f.u ? ` --until ${f.u}` : '') +
    (f.user && f.user !== 'root' ? ` --user ${f.user}` : '') +
    (f.note ? ` --note ${f.note}` : '');
  const newForm = () => {
    const f = S.form;
    return `<a class="back" href="#" data-do="close">‹ 全部机器</a><h2>接入新机器</h2>
  <p>机器要能访问外网，系统是带 systemd 的 Linux。机器在内网、外面连不进去也可以。</p>
  <form data-submit="invite" novalidate>
  <label>名字<small>以后用 <code>ssh 名字.hop</code> 登录，接入后不能改</small><input data-form="n" value="${esc(f.n)}" placeholder="例如 vendor-d" autocomplete="off" autocapitalize="none" spellcheck="false" maxlength="40"${bad('n')}></label>${fail('n')}
  ${groupField(f.g)}${untilField(f.u)}${noteField(f.note)}
  <label>登录这台机器用哪个用户<small>一般是 root。对方的机器禁止 root 登录时，填一个能登录的用户</small><input data-form="user" value="${esc(f.user)}" placeholder="root" autocomplete="off" autocapitalize="none" spellcheck="false"></label>
  ${fail('all')}<div class="acts"><button class="pri">生成接入命令</button><button type="button" data-do="close">取消</button></div>
  <div id="line">${same(inviteLine(f))}</div></form>`;
  };
  const editForm = (
    x,
  ) => `<section><h3>修改资料</h3><form data-submit="edit" novalidate>${groupField(S.form.g)}${untilField(S.form.u)}${noteField(S.form.note)}
  ${fail('all')}<div class="acts"><button class="pri">保存</button><button type="button" data-do="noedit">取消</button></div></form></section>`;
  const invitation = (x) => `curl -fsSL https://${HOST}/install.sh | bash -s -- ${S.fresh[x.n]}`;
  const letter = (x) =>
    `请在要接入的机器上，用 root 执行下面这条命令：\n\n${invitation(x)}\n\n执行完，屏幕上会显示一个 16 位的核对码，请把它发给我。\n这条命令 24 小时内有效，只能用一次。`;

  const about = (
    x,
  ) => `<section><div class="who"><h3>资料</h3>${x.s === 'dead' ? '' : '<button class="small" data-do="edit">修改</button>'}</div><dl>
  <dt>分组</dt><dd>${esc(x.g || '没有分组')}</dd>${x.note ? `<dt>备注</dt><dd>${esc(x.note)}</dd>` : ''}<dt>到期</dt><dd>${x.until ? `${x.until} 结束时自动吊销` : '一直有效'}</dd>
  <dt>登录用户</dt><dd>${esc(x.user)}</dd>${x.os ? `<dt>系统</dt><dd>${esc(x.os)}</dd><dt>主机名</dt><dd>${esc(x.host)}</dd><dt>来源地址</dt><dd>${x.ip}</dd>` : ''}${x.at ? `<dt>接入时间</dt><dd>${x.at}</dd>` : ''}</dl></section>`;
  const recent = (x) => {
    const e = S.ev.filter((e) => e[2] === x.n).slice(0, 5);
    return e.length
      ? `<section><div class="who"><h3>最近的记录</h3><a class="dim" href="#" data-do="logof" data-arg="${esc(x.n)}">这台机器的全部记录</a></div><ul class="plain">${e.map((e) => `<li class="ev"><time>${when(e[0])}</time><span>${esc(sentence(e))}</span></li>`).join('')}</ul></section>`
      : '';
  };
  const killer = (x) => {
    const word = x.s === 'inv' ? '作废这条命令' : '吊销这台机器';
    if (S.ask !== 'revoke')
      return `<section><button class="warn" data-do="ask" data-arg="revoke">${word}</button></section>`;
    return x.s === 'inv'
      ? `<section><h3>作废 ${esc(x.n)} 的接入命令？</h3><p>对方再执行这条命令会失败。以后可以用同一个名字重新接入。</p>${fail('revoke')}<div class="acts"><button class="warn pri" data-do="revoke">作废</button><button data-do="noask">取消</button></div>${same('ssh hop revoke ' + x.n)}</section>`
      : `<section><h3>吊销 ${esc(x.n)}？</h3><p>它会立刻断开${x.logins?.length ? `，${esc(x.logins.map((l) => l[0]).join('、'))} 正在进行的登录也会断开` : ''}，之后不能再连上来。这一步不能撤销，要再用这台机器，得重新接入。</p>${fail('revoke')}<div class="acts"><button class="warn pri" data-do="revoke">吊销</button><button data-do="noask">取消</button></div>${same('ssh hop revoke ' + x.n)}</section>`;
  };
  const detail = () => {
    const x = cur();
    if (!x) return '';
    const head = `<a class="back" href="#" data-do="close">‹ 全部机器</a><h2>${esc(x.n)}</h2><p class="state"><i class="dot ${x.s}"></i><b>${stateOf(x)}</b>${timeOf(x) ? '，' + timeOf(x) : ''}</p>${S.done ? `<p class="done" role="status">${esc(S.done)}</p>` : ''}`;
    if (S.mode === 'edit') return head + editForm(x);

    if (x.s === 'inv') {
      if (S.fresh[x.n])
        return (
          head +
          `<section><h3>把这条命令发给对方</h3>${run(THEIRS, invitation(x))}<div class="acts" style="margin-top:12px"><button data-do="copy" data-arg="${esc(letter(x))}">连同说明一起复制</button></div>
      <p>24 小时内有效，只能用一次。<b>命令只显示这一次</b>，离开这个页面后要重新生成。</p></section>
      <section><h3>接下来</h3><ol><li>对方执行后，机器上会显示一个核对码。</li><li>这个页面会自动变成核对页面，把对方发来的核对码填进去。</li><li>对上了，机器约 10 秒后自动连上。</li></ol></section>${about(x)}${killer(x)}`
        );
      return (
        head +
        `<section><p>${x.due ? '命令已经生成过，还没有机器执行。命令只在生成时显示一次，找不到了可以重新生成，旧的那条会作废。' : '24 小时内没有机器执行这条命令，它已经失效。重新生成一条发给对方。'}</p>${fail('again')}<div class="acts"><button class="${x.due ? '' : 'pri'}" data-do="again">重新生成接入命令</button></div></section>${about(x)}${killer(x)}`
      );
    }
    if (x.s === 'wait')
      return (
        head +
        `<section><h3>填对方发来的核对码</h3><p>执行命令的那台机器，屏幕上会显示 16 位核对码。由 hop 比对，对上了才放行。</p>
      <form data-submit="confirm" novalidate><input class="code" id="code" aria-label="对方发来的核对码" value="${esc(S.typed)}" placeholder="XXXX-XXXX-XXXX-XXXX" autocomplete="off" autocapitalize="characters" spellcheck="false" style="margin-top:12px"${bad('code')}>${fail('code')}
      <div class="acts"><button class="pri">核对并允许接入</button>${S.ask === 'refuse' ? '' : '<button type="button" class="warn" data-do="ask" data-arg="refuse">不是要接入的机器</button>'}</div></form>
      ${S.ask === 'refuse' ? `<div class="alert"><b>拒绝这台机器？</b><p>它的密钥会永久作废。要接入正确的机器，重新生成一条命令。</p>${fail('refuse')}<div class="acts"><button class="warn pri" data-do="refuse">拒绝</button><button data-do="noask">取消</button></div></div>` : ''}
      ${same(`ssh hop confirm ${x.n} 核对码`)}</section>
      <section><h3>执行命令的机器</h3><dl><dt>主机名</dt><dd>${esc(x.host)}</dd><dt>系统</dt><dd>${esc(x.os)}</dd><dt>来源地址</dt><dd>${x.ip}</dd></dl><p class="dim">这几项是机器自己报的，只能参考，以核对码为准。</p></section>`
      );
    if (x.s === 'dead')
      return (
        head +
        `<section><p>${esc(x.why)}。它的密钥已经永久作废，不能再连上来。</p><div class="acts"><button class="pri" data-do="reuse">用这个名字重新接入</button></div></section>${recent(x)}`
      );

    const help =
      {
        mute: x.refused
          ? '<p>短时间内有人多次登录失败，机器的 sshd 暂时拒绝所有经 hop 的登录，最长 10 分钟后自动恢复，不用处理。反复出现的话，多半是有人在用这台机器上没有的公钥反复尝试。</p>'
          : '<p>机器和 hop 之间的连接正常，但机器上的 sshd 没有回应，所以登录不了。请能接触到机器的人检查 sshd 是否在运行。</p>',
        off: x.never
          ? '<p>通常 10 秒内会连上，页面会自动更新。超过 1 分钟还没连上，用下面的命令查原因：</p>' +
            run(THEIRS, `curl -fsSL https://${HOST}/install.sh | bash -s -- --check`)
          : '<p>可能是关机、断网，或者机器访问不了 hop。恢复之后会自己连上，不用重新接入。机器开着却一直离线，用下面的命令查原因：</p>' +
            run(THEIRS, `curl -fsSL https://${HOST}/install.sh | bash -s -- --check`),
        conn: '',
      }[x.s] ?? cmd('ssh ' + sshTo(x), { big: true });
    const key = x.badkey
      ? `<div class="alert"><b>主机密钥和接入时不同</b><p>对方重装过系统或换了机器，就会这样；也可能是有人冒充。先向对方问清楚：确实重装过，就吊销它，再用同一个名字重新接入；说不清楚，就不要登录。</p></div>`
      : '';
    const checked =
      x.s === 'up' || x.s === 'mute'
        ? `<p class="dim">${x.check ? `${x.check} 分钟前` : '刚刚'}检查过登录服务。<button class="link" data-do="check"${S.busy === 'check' ? ' disabled' : ''}>${S.busy === 'check' ? '正在检查…' : '立刻检查'}</button></p>${fail('check')}`
        : '';
    const using =
      x.s === 'off'
        ? ''
        : `<section><div class="who"><h3>正在登录</h3>${x.logins.length && S.ask !== 'kick' ? `<button class="small" data-do="ask" data-arg="kick">${x.logins.length > 1 ? '全部断开' : '断开'}</button>` : ''}</div>${x.logins.length ? `<ul class="plain">${x.logins.map((l) => `<li>${esc(l[0])}，${when(l[1])} 起</li>`).join('')}</ul>${S.ask === 'kick' ? `<p>断开${x.logins.length > 1 ? `这 ${x.logins.length} 个登录` : `${esc(x.logins[0][0])} 的登录`}？没保存的内容会丢失。机器仍然连着，可以重新登录。</p>${fail('kick')}<div class="acts"><button class="warn pri" data-do="kick">断开</button><button data-do="noask">取消</button></div>${same('ssh hop kick ' + x.n)}` : ''}` : '<p>没有人</p>'}</section>`;
    return (
      head +
      key +
      help +
      checked +
      (x.on ? `<section><h3>最近 7 天</h3>${week(x)}</section>` : '') +
      using +
      about(x) +
      recent(x) +
      killer(x)
    );
  };
  const machines = () => {
    if (!S.ms.length && S.mode !== 'new')
      return `<div class="page"><h1>还没有机器</h1><p>接入第一台只要三步：</p><ol><li>给它起个名字，生成一条接入命令。</li><li>请能操作那台机器的人用 root 执行，再把屏幕上的核对码发给你。</li><li>把核对码填进来。对上之后，就能用 <code>ssh 名字.hop</code> 登录。</li></ol><div class="acts"><button class="pri" data-do="new">接入第一台机器</button></div></div>`;
    if (!S.ms.length) return `<div class="page" style="max-width:560px">${newForm()}</div>`;
    return `<div class="two${S.open ? ' open' : ''}">${list()}<div class="side">${S.mode === 'new' ? newForm() : detail()}</div></div>`;
  };

  // ---- 人员 ----
  const live = () => S.ms.filter((x) => ['up', 'mute', 'off', 'conn'].includes(x.s));
  // 这两条命令由 hop 里同一个函数生成，ssh hop person add、rm 显示的也是它们
  const targets = () =>
    live()
      .map((x) => `${x.user}@${x.n}.hop`)
      .join(' ');
  const installKeys = () => `pub=$(ssh hop keys) && for m in ${targets()}; do
  echo "$pub" | ssh $m 'while read -r k; do grep -qsxF "$k" ~/.ssh/authorized_keys || printf "\\n%s\\n" "$k" >> ~/.ssh/authorized_keys; done' && echo "$m 已装好" || echo "$m 没装上"
done`;
  const removeKeys = (n) => `for m in ${targets()}; do
  ssh -n $m 'sed -i.hop "/ hop:${n.replace(/\./g, '\\.')}\\$/d" ~/.ssh/authorized_keys && rm ~/.ssh/authorized_keys.hop' && echo "$m 已删除" || echo "$m 没删掉"
done`;
  const offline = () => {
    const o = live()
      .filter((x) => x.s !== 'up')
      .map((x) => x.n);
    return o.length ? `<p class="dim">${esc(o.join('、'))} 现在登录不了，会显示没有成功。等恢复后再执行一次。</p>` : '';
  };
  const personForm = () => {
    const who = S.mode === 'key' ? S.sel2 : '';
    return `<form data-submit="person" novalidate style="max-width:640px">
  ${who ? `<h1>给 ${esc(who)} 加一把公钥</h1>` : `<h1>加人</h1><label>名字<input data-person="n" value="${esc(S.person.n)}" autocomplete="off" spellcheck="false"${bad('n')}></label>${fail('n')}`}
  <label>公钥<small>请${who === 'alice' ? '在要用的电脑上' : '对方在自己的电脑上'}执行 <code>cat ~/.ssh/id_ed25519.pub</code>，把输出的那一行粘贴到这里</small><textarea data-person="k" placeholder="ssh-ed25519 AAAA…" spellcheck="false"${bad('k')}>${esc(S.person.k)}</textarea></label>${fail('k')}
  ${fail('all')}<div class="acts"><button class="pri">${who ? '加上这把公钥' : '加入'}</button><button type="button" data-do="closeperson">取消</button></div></form>`;
  };
  const people = () => {
    if (S.mode === 'person' || S.mode === 'key') return `<div class="page">${personForm()}</div>`;
    const a = S.added,
      r = S.removed,
      note = a
        ? `<div class="done" role="status"><b>${a.isNew ? `已加入 ${esc(a.n)}` : `已给 ${esc(a.n)} 加上这把公钥`}</b>
      ${a.isNew ? `<p>把 <code>https://${HOST}</code> 发给 ${esc(a.n)}，页面上有第一次使用的配置方法。</p>` : ''}
      ${live().length ? `<p>以后接入的机器会自动带上这把公钥。已经接入的 ${live().length} 台上还没有，要补装上去，否则 ${esc(a.n)} 登录不了这几台。可以重复执行，已经有的会跳过。</p>${run(MINE, installKeys())}${offline()}` : ''}</div>`
        : r
          ? `<div class="done" role="status"><b>已移除 ${esc(r)}</b><p>${esc(r)} 不能再通过 hop 登录任何机器。但机器上还留着 ${esc(r)} 的公钥，在能直接访问到机器的网络里仍然可以登录。用下面的命令把公钥从机器上删掉。</p>${run(MINE, removeKeys(r))}${offline()}</div>`
          : '';
    return `<div class="page"><div class="who"><h1>人员</h1><button class="pri" data-do="addperson">加人</button></div>
    <p>这里的每个人都能登录所有机器，也能接入、吊销机器和增减人员。只加完全信任的人。</p>${note}
    ${S.ps
      .map(
        (
          p,
        ) => `<div class="person"><div><h3>${esc(p.n)}</h3><span class="dim">${p.n === 'alice' ? '这是你' : `${p.at} 加入`}</span></div>
      <ul class="plain">${p.keys.map((k) => `<li>${esc(k[2] || '没有注释的公钥')}<br><span class="dim">${k[0]}，<code>${k[1]}</code>，${k[3] === '正在使用' ? '正在使用' : k[3] ? k[3] + ' 用过' : '还没用过'}</span></li>`).join('')}</ul>
      <div class="acts"><button class="small" data-do="addkey" data-arg="${esc(p.n)}">加公钥</button>${p.n === 'alice' ? '' : `<button class="small warn" data-do="ask" data-arg="rm:${esc(p.n)}">移除</button>`}</div>
      ${S.ask === 'rm:' + p.n ? `<div class="alert wide"><b>移除 ${esc(p.n)}？</b><p>${esc(p.n)} 正在进行的登录会立刻断开，打开的网页也会退出，之后不能再使用 hop。</p>${fail('rm')}<div class="acts"><button class="warn pri" data-do="rm" data-arg="${esc(p.n)}">移除</button><button data-do="noask">取消</button></div>${same('ssh hop person rm ' + p.n)}</div>` : ''}</div>`,
      )
      .join('')}
    ${live().length ? `<details style="margin-top:28px;border-top:1px solid var(--line);padding-top:18px"><summary>有人能打开这个网页，却登录不了某台机器？</summary><p>多半是那台机器接入的时候，这个人还没有加入，机器上没有这个人的公钥。用下面的命令把所有人的公钥补装到所有机器上，已经有的会跳过。</p>${run(MINE, installKeys())}${offline()}</details>` : ''}</div>`;
  };

  // ---- 记录 ----
  const records = () => {
    const f = S.f,
      from = { 1: 144, 7: 0, 30: -999, all: -9999 }[f.t];
    const hit = S.ev.filter(
      (e) => e[0] >= from && (!f.m || e[2] === f.m) && (!KINDS[f.k] || KINDS[f.k].includes(e[1])),
    );
    const days = [...new Set(hit.map((e) => Math.floor(e[0] / 24)))],
      opt = (v, t, c) => `<option value="${esc(v)}"${String(v) === String(c) ? ' selected' : ''}>${esc(t)}</option>`;
    return `<div class="page"><h1>记录</h1><p>谁在什么时候登录了哪台机器、多久，以及机器的接入和上下线。登录后输入的内容 hop 看不到，也没有记录。保留一年。</p>
    <div class="filters"><label>时间<select data-filter="t">${opt(1, '今天', f.t)}${opt(7, '最近 7 天', f.t)}${opt(30, '最近 30 天', f.t)}${opt('all', '全部', f.t)}</select></label>
    <label>机器<select data-filter="m">${opt('', '全部', f.m)}${S.ms.map((x) => opt(x.n, x.n, f.m)).join('')}</select></label>
    <label>事情<select data-filter="k">${Object.keys(KINDS)
      .map((k) => opt(k, k, f.k))
      .join('')}</select></label></div>
    ${
      days
        .map(
          (d) =>
            `<h3 class="day">${dayName(d)}</h3><ul class="log">${hit
              .filter((e) => Math.floor(e[0] / 24) === d)
              .map(
                (e) =>
                  `<li><time>${clock(e[0])}</time><span>${e[2] ? `<a href="#" data-do="goto" data-arg="${esc(e[2])}">${esc(e[2])}</a>` : ''}</span><span>${esc(sentence(e))}</span></li>`,
              )
              .join('')}</ul>`,
        )
        .join('') ||
      `<p class="none" style="padding-left:0">${S.ev.length ? '这个范围里没有记录。' : '还没有记录。接入第一台机器后，这里会列出发生过的事。'}</p>`
    }
    ${days.length && f.t !== '1' ? '<div class="acts"><button data-do="more">更早的记录</button></div>' : ''}</div>`;
  };

  // ---- 没有登录 ----
  const SSHCONF = `Host hop\n  HostName ${HOST}\n  Port 17300\n  IdentityFile ~/.ssh/id_ed25519\n  IdentitiesOnly yes\n\nHost *.hop\n  ProxyJump hop\n  User root\n  UserKnownHostsFile ~/.ssh/known_hosts ~/.ssh/known_hosts.hop`;
  const gate = () => `<div class="gate"><div class="logo">hop</div>
  ${S.scene === 'used' ? '<div class="alert" role="alert"><b>这个登录链接已经失效</b><p>链接只能用一次，5 分钟内有效。再执行一次下面的命令，打开新的链接。</p></div>' : S.scene === 'expired' ? '<div class="alert" role="alert"><b>登录已失效，请重新登录</b><p>超过 7 天没有使用，或者在别处退出了登录。</p></div>' : ''}
  <h1>用 SSH 密钥登录</h1><p>在你的电脑上执行下面的命令，打开它给出的链接。这里没有密码。</p>${cmd('ssh hop web', { big: true })}<p class="dim">要在手机上打开，执行 <code>ssh hop web --qr</code>，用手机扫终端里的二维码。</p>
  <details><summary>第一次在这台电脑上使用？先配置一次</summary>
  <ol><li>请 hop 的管理者把你的公钥加进来。查看公钥：<code>cat ~/.ssh/id_ed25519.pub</code></li><li>把这一段加到 <code>~/.ssh/config</code>：${cmd(SSHCONF)}</li>
  <li>执行 <code>ssh hop web</code>。第一次连接时 ssh 会让你确认指纹，应该是：${cmd('SHA256:Jx4nB0rTqvE1mYh7sWc2KpZd9uLfA6gQo3iXeR8tN5M')}</li>
  <li>取回所有机器的主机密钥，登录新机器时就不会再提示“无法确认真实性”。以后有新机器接入，再执行一次：${cmd('ssh hop known-hosts > ~/.ssh/known_hosts.hop')}</li></ol></details></div>`;

  // ---- 整页 ----
  const loggedOut = () => ['login', 'used', 'expired'].includes(S.scene);
  const path = () =>
    S.scene === 'used'
      ? '/login'
      : loggedOut()
        ? '/'
        : S.page === 'p'
          ? S.mode === 'person'
            ? '/people/new'
            : '/people'
          : S.page === 'e'
            ? '/log' + (S.f.m ? '?machine=' + S.f.m : '')
            : S.mode === 'new'
              ? '/new'
              : S.open && S.sel
                ? '/m/' + S.sel
                : '/';
  const shell = (
    body,
  ) => `<div class="top"><a class="logo" href="#" data-do="page" data-arg="m">hop</a><nav aria-label="主导航">${[
    ['m', '机器'],
    ['p', '人员'],
    ['e', '记录'],
  ]
    .map(([k, t]) => `<a href="#" data-do="page" data-arg="${k}"${S.page === k ? ' aria-current="page"' : ''}>${t}</a>`)
    .join('')}</nav>
  <details class="me"><summary>alice</summary><div><button data-do="logout">退出登录</button><button data-do="logout">退出所有浏览器</button></div></details></div>
  ${S.scene === 'down' ? '<p class="lost" role="alert">连不上 hop，正在重试。下面是 14:58 的情况，可能已经变了。</p>' : ''}<div${S.scene === 'down' ? ' class="stale"' : ''}>${body}</div>`;
  const ctx = () => {
    const x = cur();
    if (S.scene === 'login')
      return '终端里执行 <code>ssh hop web</code>，会显示：<code>https://hop.example.com/login#M7RD-4KQX-…</code>“5 分钟内有效，只能用一次”。<button data-do="enter">假装打开了链接</button>';
    if (loggedOut()) return '<button data-do="enter">假装重新登录了</button>';
    if (S.scene === 'fail') return '这种情况下，每个操作都会失败。随便试一个，比如“立刻检查”或“吊销”。';
    if (S.scene === 'down') return '这种情况下，所有按钮都不能用，恢复后页面自己变回来。';
    if (S.page === 'm' && S.mode !== 'new' && x?.s === 'inv' && x.due)
      return `<button data-do="ran">假装对方已经在 ${esc(x.n)} 上执行了命令</button>`;
    if (S.page === 'm' && S.mode !== 'new' && x?.s === 'wait' && (S.open || !$('#frame').classList.contains('phone')))
      return `对方发来的核对码：<code>${x.code.match(/.{4}/g).join('-')}</code><button data-do="type" data-arg="${x.code}">填正确的</button><button data-do="type" data-arg="K7QF2MXA9DTET4VM">填一个错的</button>`;
    if (S.page === 'p' && ['person', 'key'].includes(S.mode))
      return '<button data-do="paste" data-arg="pub">假装粘贴了公钥</button><button data-do="paste" data-arg="priv">假装误粘了私钥</button>';
    return '';
  };
  const draw = () => {
    $('#app').innerHTML = loggedOut()
      ? gate()
      : shell(S.page === 'm' ? machines() : S.page === 'p' ? people() : records());
    $('#ctx').innerHTML = ctx();
    $('#addr').textContent = 'https://' + HOST + path();
    $('#d-scene').value = S.scene;
    $('#tip').hidden = true;
    if (S.scene === 'down')
      for (const b of $('#app').querySelectorAll('.stale button:not([data-do=copy]),.stale input,.stale select'))
        b.disabled = true;
  };

  // ---- 操作 ----
  const FAIL = '没有成功，hop 内部出错了，什么都没有改变。可以再试一次。';
  const broken = (k) => S.scene === 'fail' && ((S.err = { [k]: FAIL }), true);
  const rnd = (n, k) =>
    [...Array(n)]
      .map(() => [...Array(k)].map(() => 'ABCDEFGHJKLMNPQRSTUVWXYZ23456789'[(Math.random() * 32) | 0]).join(''))
      .join('-');
  const later = (ms, f) => {
    const s = S;
    setTimeout(() => {
      if (s === S) {
        f();
        draw();
      }
    }, ms);
  };
  const clean = () => {
    S.mode = '';
    S.ask = '';
    S.err = {};
    S.done = '';
    S.typed = '';
    S.added = S.removed = null;
  };
  const select = (n) => {
    clean();
    S.page = 'm';
    S.sel = n;
    S.open = true;
  };
  const act = {
    page: (a) => {
      clean();
      S.page = a;
      S.open = false;
    },
    sel: select,
    goto: select,
    pick: (a) => {
      S.pick = a;
    },
    close: () => {
      clean();
      S.open = false;
    },
    new: () => {
      clean();
      S.page = 'm';
      S.mode = 'new';
      S.open = true;
      S.form = seed().form;
    },
    reuse: () => {
      const x = cur();
      clean();
      S.mode = 'new';
      S.form = { n: x.n, g: x.g, u: '', user: x.user === 'root' ? '' : x.user, note: x.note };
    },
    edit: () => {
      const x = cur();
      clean();
      S.mode = 'edit';
      S.form = { ...seed().form, g: x.g, u: x.until, note: x.note };
    },
    noedit: clean,
    ask: (a) => {
      S.ask = a;
      S.err = {};
      S.done = '';
    },
    noask: () => {
      S.ask = '';
      S.err = {};
    },
    again: () => {
      if (broken('again')) return;
      const x = cur();
      S.fresh[x.n] = rnd(2, 4);
      x.due = '明天 15:00';
      x.since = NOW;
      S.err = {};
      log('invited', x.n, 'alice');
    },
    ran: () => {
      const x = cur();
      clean();
      Object.assign(x, {
        s: 'wait',
        since: NOW,
        os: 'Ubuntu 24.04，x86_64',
        host: x.n + '-host',
        ip: '198.51.100.7',
        code: rnd(1, 16),
      });
      delete S.fresh[x.n];
      log('enrolled', x.n);
    },
    type: (a) => {
      S.typed = a.match(/.{4}/g).join('-');
      S.err = {};
    },
    refuse: () => {
      if (broken('refuse')) return;
      const x = cur();
      clean();
      Object.assign(x, { s: 'dead', since: NOW, why: 'alice 拒绝了这次接入' });
      S.pick = 'use';
      log('refused', x.n, 'alice');
    },
    revoke: () => {
      if (broken('revoke')) return;
      const x = cur(),
        was = x.s;
      clean();
      Object.assign(x, {
        s: 'dead',
        since: NOW,
        why: was === 'inv' ? 'alice 作废了接入命令' : 'alice 手动吊销',
        logins: [],
        badkey: false,
      });
      log('revoked', x.n, 'alice');
    },
    kick: () => {
      if (broken('kick')) return;
      const x = cur(),
        n = x.logins.length;
      log('kicked', x.n, 'alice', { c: n });
      x.logins = [];
      S.ask = '';
      S.done = `已断开 ${n} 个登录`;
    },
    check: () => {
      S.busy = 'check';
      S.err = {};
      S.done = '';
      later(1200, () => {
        S.busy = '';
        if (broken('check')) return;
        const x = cur();
        x.check = 0;
        S.done = x.refused ? '检查过了，仍然暂时拒绝登录' : x.s === 'mute' ? '检查过了，登录服务仍然没响应' : '检查过了，登录服务正常';
      });
    },
    logof: (a) => {
      clean();
      S.page = 'e';
      S.f = { t: '7', m: a, k: '全部' };
    },
    more: () => {
      S.f.t = 'all';
    },
    addperson: () => {
      clean();
      S.mode = 'person';
      S.person = { n: '', k: '' };
    },
    addkey: (a) => {
      clean();
      S.mode = 'key';
      S.sel2 = a;
      S.person = { n: a, k: '' };
    },
    closeperson: clean,
    paste: (a) => {
      S.err = {};
      if (S.mode === 'person') S.person.n ||= 'carol';
      S.person.k =
        a === 'pub'
          ? 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleExampleExampleExampleExampleExample carol@home'
          : '-----BEGIN OPENSSH PRIVATE KEY-----\n（示例，不是真的私钥）\n-----END OPENSSH PRIVATE KEY-----';
    },
    rm: (a) => {
      if (broken('rm')) return;
      S.ps = S.ps.filter((p) => p.n !== a);
      clean();
      S.removed = a;
      for (const x of S.ms) if (x.logins) x.logins = x.logins.filter((l) => l[0] !== a);
      log('person_removed', '', 'alice', { p: a });
    },
    logout: () => {
      S = seed('login');
    },
    enter: () => {
      S = seed('daily');
    },
    reset: () => {
      S = seed(S.scene);
    },
  };
  const submit = {
    invite: () => {
      const f = S.form,
        n = f.n
          .trim()
          .toLowerCase()
          .replace(/\.hop$/, ''),
        old = S.ms.find((x) => x.n === n && x.s !== 'dead');
      S.err = {};
      if (!n) S.err.n = '请填一个名字';
      else if (!/^[a-z0-9][a-z0-9-]{0,30}$/.test(n))
        S.err.n = '机器名只能用字母、数字和连字符，以字母或数字开头，最长 31 个字符';
      else if (old)
        S.err.n =
          old.s === 'inv'
            ? `${n} 已经有一条接入命令，要换一条就打开它重新生成`
            : `已经有一台叫 ${n} 的机器，换一个名字`;
      if (f.u && f.u < '2026-12-22') S.err.u = '到期日不能早于今天';
      if (/\s/.test(f.g.trim())) S.err.g = '分组名里不能有空格和看不见的字符';
      if (Object.keys(S.err).length || broken('all')) return;
      S.ms = S.ms.filter((x) => x.n !== n);
      S.ms.push({
        n,
        g: f.g.trim(),
        s: 'inv',
        since: NOW,
        note: f.note.trim(),
        user: f.user.trim() || 'root',
        until: f.u,
        due: '明天 15:00',
      });
      select(n);
      S.fresh[n] = rnd(2, 4);
      S.pick = 'use';
      S.q = '';
      log('invited', n, 'alice');
    },
    confirm: () => {
      const x = cur(),
        t = S.typed.toUpperCase().replace(/[^A-Z0-9]/g, '');
      S.err = {};
      S.ask = '';
      if (!t) S.err.code = '请填对方发来的核对码';
      else if (t.length !== 16) S.err.code = `核对码是 16 位，收到的是 ${t.length} 位`;
      else if (t !== x.code) {
        S.err.code = '核对码对不上，没有放行。请对方重新看一遍屏幕；还是对不上，说明这不是要接入的机器，应该拒绝。';
        log('code_mismatch', x.n, 'alice');
      }
      if (S.err.code || broken('code')) return;
      clean();
      Object.assign(x, { s: 'off', never: true, since: NOW, logins: [], bad: [], on: null, at: '2026-12-22' });
      log('confirmed', x.n, 'alice');
      later(2600, () => {
        Object.assign(x, { s: 'conn', never: false });
        log('online', x.n, '', { ip: x.ip });
        later(2000, () =>
          Object.assign(x, { s: 'up', since: NOW, from: NOW - 0.05, on: [[NOW - 0.05, NOW]], check: 0 }),
        );
      });
    },
    edit: () => {
      const x = cur(),
        f = S.form;
      S.err = {};
      if (f.u && f.u < '2026-12-22') S.err.u = '到期日不能早于今天';
      if (/\s/.test(f.g.trim())) S.err.g = '分组名里不能有空格和看不见的字符';
      if (S.err.u || S.err.g || broken('all')) return;
      const t = [
        [f.g.trim() !== x.g, f.g.trim() ? `分组改为“${f.g.trim()}”` : '去掉了分组'],
        [f.u !== x.until, f.u ? `到期改为 ${f.u}` : '到期改为一直有效'],
        [f.note.trim() !== x.note, f.note.trim() ? `备注改为“${f.note.trim()}”` : '去掉了备注'],
      ]
        .filter((c) => c[0])
        .map((c) => c[1])
        .join('，');
      if (f.u !== x.until) x.soon = '';
      Object.assign(x, { g: f.g.trim(), until: f.u, note: f.note.trim() });
      clean();
      S.done = t ? '已保存' : '没有改动';
      if (t) log('updated', x.n, 'alice', { t });
    },
    person: () => {
      const isNew = S.mode === 'person',
        p = S.person,
        n = p.n.trim(),
        k = p.k.trim();
      S.err = {};
      if (isNew) {
        if (!n) S.err.n = '请填名字';
        else if (!/^[\p{L}\p{N}][\p{L}\p{N}_.-]{0,30}$/u.test(n)) S.err.n = '人名只能用字母、数字和 - _ .，以字母或数字开头，最长 31 个字符，不能有空格';
        else if (S.ps.some((x) => x.n === n)) S.err.n = `已经有 ${esc(n)} 了。要加一把公钥，点名字旁边的“加公钥”`;
      }
      if (/PRIVATE KEY/.test(k)) {
        S.err.k = '这是私钥，已经清掉，没有发给 hop。私钥不要给任何人；这里要的是文件名以 .pub 结尾的那一份。';
        p.k = '';
      } else if (!k) S.err.k = '请粘贴公钥';
      else if (!/^(ssh-(ed25519|rsa)|ecdsa-sha2-\S+|sk-\S+)\s+[A-Za-z0-9+/=]{40,}/.test(k))
        S.err.k = '这不是一把完整的公钥。公钥是一整行，以 ssh-ed25519 或 ssh-rsa 之类的类型开头';
      if (Object.keys(S.err).length || broken('all')) return;
      const [type, blob, note] = k.split(/\s+/),
        key = [type === 'ssh-rsa' ? 'RSA' : 'ED25519', 'SHA256:Wb5t…c1Hq', note || '', ''];
      if (isNew) S.ps.push({ n, at: '2026-12-22', keys: [key] });
      else S.ps.find((x) => x.n === n).keys.push(key);
      clean();
      S.added = { n, isNew, k: type + ' ' + blob };
      log(isNew ? 'person_added' : 'person_key_added', '', 'alice', { p: n });
    },
  };
  const copy = (b, t) => {
    const say = (x) => {
      const o = (b.dataset.t ||= b.textContent);
      b.textContent = x;
      setTimeout(() => {
        if (b.isConnected) b.textContent = o;
      }, 1600);
    };
    navigator.clipboard.writeText(t).then(
      () => say('已复制'),
      () => say('请手动选中'),
    );
  };

  document.addEventListener('click', (e) => {
    const b = e.target.closest('[data-do]');
    if (!b) return;
    e.preventDefault();
    if (b.disabled) return;
    const { do: d, arg: a } = b.dataset;
    if (d === 'copy') return copy(b, a);
    const was = S.open;
    act[d](a);
    draw();
    if (S.open && !was) $('#app').scrollIntoView({ block: 'nearest' });
    if (d === 'new') $('[data-form=n]')?.focus();
    if (d === 'type') $('#code')?.focus();
  });
  document.addEventListener('submit', (e) => {
    e.preventDefault();
    submit[e.target.dataset.submit]();
    draw();
    $('[aria-invalid=true]')?.focus();
  });
  document.addEventListener('input', (e) => {
    const t = e.target,
      d = t.dataset;
    if (d.form) {
      S.form[d.form] = t.value;
      if ($('#line')) $('#line').innerHTML = same(inviteLine(S.form));
    } else if (d.person) S.person[d.person] = t.value;
    else if (t.id === 'code') S.typed = t.value;
    else if (t.id === 'q') {
      S.q = t.value;
      $('#rows').innerHTML = rows();
    } else if (d.filter) {
      S.f[d.filter] = t.value;
      draw();
    } else if (t.id === 'd-scene') {
      S = seed(t.value);
      draw();
      history.replaceState(null, '', '#' + t.value);
    } else if (t.id === 'd-width') $('#frame').classList.toggle('phone', t.value === 'phone');
    else if (t.id === 'd-theme') document.documentElement.dataset.theme = t.value;
  });
  document.addEventListener('pointermove', (e) => {
    const s = e.target.closest?.('[data-tip]'),
      t = $('#tip');
    t.hidden = !s;
    if (!s) return;
    const [a, b] = s.dataset.tip.split('|');
    t.replaceChildren(Object.assign(document.createElement('b'), { textContent: a }), b);
    t.style.left = Math.min(e.clientX + 14, innerWidth - t.offsetWidth - 8) + 'px';
    t.style.top = e.clientY + 18 + 'px';
  });

  // 地址后面可以带要看的情况，例如 console.html#empty，或 #m=vendor-a&phone&dark
  $('#d-scene').innerHTML = Object.entries(SCENES)
    .map(([k, t]) => `<option value="${k}">${t}</option>`)
    .join('');
  const open = () => {
    const h = new URLSearchParams(location.hash.slice(1)),
      scene = Object.keys(SCENES).find((k) => h.has(k)) || 'daily';
    S = seed(scene);
    if (h.has('m')) select(h.get('m'));
    if (h.has('page')) act.page(h.get('page'));
    if (h.has('do')) act[h.get('do')](h.get('arg') || '');
    if (h.has('phone')) {
      $('#d-width').value = 'phone';
      $('#frame').classList.add('phone');
    }
    for (const t of ['light', 'dark'])
      if (h.has(t)) {
        $('#d-theme').value = t;
        document.documentElement.dataset.theme = t;
      }
    draw();
  };
  addEventListener('hashchange', open);
  open();
}
