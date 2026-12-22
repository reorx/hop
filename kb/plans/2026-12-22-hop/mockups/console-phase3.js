// 第 3 期网页原型的假数据和交互，在第 2 期的 console.js 上改的。正式实现由服务器渲染页面，
// 这份代码不进产品，只用来看每种情况长什么样、写什么字。时间是从 12 月 16 日 0 点起的小时数。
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
      alert: '12h',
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
      logins: [['王工', 157.9]],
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
    {
      n: 'cloud-1',
      g: '自有服务器',
      s: 'up',
      direct: true,
      addr: 'cloud-1.example.com',
      since: -300,
      sinceText: '2026-12-03 12:04',
      note: '官网',
      user: 'root',
      on: [[0, NOW]],
      bad: [],
      logins: [],
      until: '',
      at: '2026-12-03',
      check: 4,
    },
    {
      n: 'cloud-2',
      g: '',
      s: 'off',
      direct: true,
      addr: '192.0.2.77:2222',
      since: 157.2,
      note: '测试环境',
      user: 'root',
      on: [[0, 157.2]],
      bad: [],
      logins: [],
      until: '',
      at: '2026-12-03',
      check: 1,
    },
    { n: 'old-nas', g: '自有服务器', s: 'dead', since: 82.5, note: '已经退役', user: 'root', why: 'alice 手动吊销' },
    { n: 'trial-1', g: '供应商', s: 'dead', since: 72, note: '', user: 'root', why: '到期，自动吊销' },
  ];
  // role 是管理员或成员；groups、machines 是开放给成员的分组和单台机器；past 是以前登录过、现在不能登录的
  const seedPeople = () =>
    [
      {
        n: 'alice',
        role: 'admin',
        at: '2026-10-19',
        keys: [
          ['ED25519', 'SHA256:q3Vd…8kXo', 'alice@laptop', '正在使用'],
          ['ED25519', 'SHA256:Zt1w…mP4c', 'alice@desktop', '2026-12-19 18:20'],
        ],
      },
      { n: 'bob', role: 'admin', at: '2026-11-02', keys: [['ED25519', 'SHA256:7hGa…Lr2E', 'bob@work', '今天 13:24']] },
      {
        n: '王工',
        role: 'member',
        groups: ['现场'],
        machines: ['db-1'],
        past: ['web-2'],
        at: '2026-12-02',
        keys: [['RSA 4096', 'SHA256:Nc9y…Ub0s', '', '今天 13:54']],
      },
      {
        n: 'carol',
        role: 'member',
        groups: [],
        machines: [],
        at: '2026-12-21',
        keys: [['ED25519', 'SHA256:Ye4s…t0Jd', 'carol@home', '昨天 16:31']],
      },
    ].map((p) => ({ groups: [], machines: [], past: [], ...p }));
  const seedLog = () => [
    [158.87, 'sshd_down', 'web-2', '', { refused: true }],
    [158.85, 'enrolled', 'vendor-b'],
    [158.7, 'login', 'db-1', 'alice'],
    [158.03, 'login', 'vendor-a', 'alice'],
    [157.9, 'login', 'relay-1', '王工'],
    [157.4, 'login', 'db-1', 'bob'],
    [157.2, 'offline', 'cloud-2', '', { r: 'unreachable' }],
    [157, 'web_login', '', 'alice'],
    [156.5, 'sshd_down', 'ctrl-0'],
    [155.77, 'logout', 'relay-1', '王工', { d: 1.2 }],
    [154.3, 'invited', 'vendor-c', 'bob'],
    [153.25, 'host_key_changed', 'web-1'],
    [153.2, 'online', 'web-1', '', { ip: '192.0.2.31' }],
    [152.9, 'offline', 'web-1', '', { r: 'timeout' }],
    [151.22, 'online', 'vendor-a', '', { ip: '203.0.113.17' }],
    [142.17, 'offline', 'vendor-a', '', { r: 'timeout' }],
    [136.52, 'web_login', '', 'carol'],
    [136.4, 'person_added', '', 'alice', { p: 'carol', role: 'member' }],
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
    [40.3, 'ungranted', 'web-2', 'alice', { p: '王工' }],
    [40.2, 'granted', 'db-1', 'alice', { p: '王工' }],
    [40.1, 'granted', '', 'alice', { p: '王工', g: '现场' }],
    [40, 'role_changed', '', 'alice', { p: '王工', role: 'member' }],
    [34, 'confirmed', 'db-1', 'alice'],
    [33.8, 'code_mismatch', 'db-1', 'alice'],
    [10.2, 'person_key_added', '', 'alice', { p: 'alice' }],
    [1.02, 'online', 'relay-1', '', { ip: '198.51.100.8' }],
    [1.01, 'started', '', '', { v: '0.1.0' }],
    [1, 'offline', 'relay-1', '', { r: 'server_stop' }],
    [1, 'stopped'],
    [-299.9, 'online', 'cloud-1', '', { direct: true }],
    [-300, 'added', 'cloud-1', 'alice', { a: 'cloud-1.example.com' }],
    [-1382, 'person_added', '', '', { p: 'alice' }],
    [-1382.2, 'started', '', '', { v: '0.1.0' }],
  ];
  // 和 internal/text 的 Event 一字不差，只有 web_login 是第 2 期新加的
  const REASON = {
    timeout: '，机器没有回应',
    replaced: '，机器重新连了一次',
    server_stop: '，hop 停止运行',
    unreachable: '，hop 连不上它',
  };
  const ROLE = { admin: '管理员', member: '成员' };
  const SENTENCE = {
    invited: (e) => `${e.p} 生成了接入命令`,
    enrolled: () => '机器执行了接入命令，等你确认',
    code_mismatch: (e) => `${e.p} 填的核对码对不上，没有放行`,
    confirmed: (e) => `${e.p} 核对通过，允许接入`,
    refused: (e) => `${e.p} 拒绝了这次接入`,
    updated: (e) => `${e.p} 修改了资料：${e.d.t}`,
    revoked: (e) => `${e.p} 吊销了这台机器`,
    expired: () => '到期，自动吊销',
    online: (e) => (e.d.direct ? 'hop 连上了它' : `连上 hop，来自 ${e.d.ip}`),
    offline: (e) => '断开' + (REASON[e.d.r] || ''),
    sshd_down: (e) => (e.d.refused ? '短时间内多次登录失败，机器暂时拒绝登录' : '登录服务没响应'),
    sshd_up: () => '登录服务恢复',
    host_key_changed: () => '主机密钥和接入时不同',
    key_reused: () => '另一处用同一把密钥连接，已拒绝',
    login: (e) => `${e.p} 开始登录`,
    logout: (e) => `${e.p} 结束登录，用时 ${span(e.d.d)}${e.d.r === 'ungranted' ? '，因为不再允许登录' : ''}`,
    kicked: (e) => `${e.p} 断开了 ${e.d.c} 个登录`,
    person_added: (e) => `${e.p ? e.p + ' ' : '在服务器上'}加入了${e.d.role ? ROLE[e.d.role] : ''} ${e.d.p}`,
    granted: (e) => `${e.p} 给 ${e.d.p} 开放了${e.d.g ? `分组 ${e.d.g}` : '这台机器'}`,
    ungranted: (e) => `${e.p} 不再给 ${e.d.p} 开放${e.d.g ? `分组 ${e.d.g}` : '这台机器'}`,
    role_changed: (e) => `${e.p} 把 ${e.d.p} 改成了${ROLE[e.d.role]}`,
    added: (e) => `${e.p} 加入了这台机器，由 hop 直接连接 ${e.d.a}`,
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
    接入和吊销: [
      'added',
      'invited',
      'enrolled',
      'code_mismatch',
      'confirmed',
      'refused',
      'updated',
      'revoked',
      'expired',
    ],
    人员和权限: ['person_added', 'person_key_added', 'person_removed', 'role_changed', 'granted', 'ungranted'],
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
    bellbad: '通知一直发不出去',
    nobell: '没有开启通知',
  };
  const VIEWERS = { alice: '管理员 alice', 王工: '成员 王工', carol: '成员 carol，还没有开放机器' };
  const blank = () => ({ role: 'member', groups: [], machines: [] });
  const seed = (scene = 'daily', me = 'alice') => ({
    scene,
    me,
    acc: blank(),
    res: null,
    bell: '',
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
    form: { how: 'dial', n: '', g: '', u: '', user: '', note: '', addr: '', key: '', alert: '' },
    fresh: {},
    person: { n: '', k: '' },
    f: { t: '7', m: '', k: '全部' },
    ms: scene === 'empty' ? [] : seedMachines(),
    ps: scene === 'empty' ? seedPeople().slice(0, 1) : seedPeople(),
    ev: scene === 'empty' ? [] : seedLog(),
  });
  let S = seed();
  // ---- 谁能登录哪台：管理员是所有机器，成员是开放给他的分组里的和单独开放的 ----
  const person = (n) => S.ps.find((p) => p.n === n);
  const admin = () => person(S.me)?.role === 'admin';
  const via = (p, x) =>
    x.s === 'dead'
      ? []
      : p.role === 'admin'
        ? ['admin']
        : [...(x.g && p.groups.includes(x.g) ? ['group'] : []), ...(p.machines.includes(x.n) ? ['machine'] : [])];
  const can = (p, x) => via(p, x).length > 0;
  const enrolled = () => S.ms.filter((x) => ['wait', 'up', 'mute', 'off', 'conn'].includes(x.s));
  const reach = (p) => enrolled().filter((x) => can(p, x));
  // 成员只看得到开放给他的、已经放行的机器
  const mine = () => (admin() ? S.ms : reach(person(S.me)).filter((x) => x.s !== 'wait'));
  const cur = () => mine().find((x) => x.n === S.sel);
  const names = (a) => esc(a.length > 8 ? a.slice(0, 8).join('、') + ` 等 ${a.length} 台` : a.join('、'));
  const asUser = (xs) =>
    [...new Set(xs.map((x) => x.user))]
      .map((u) => `以 ${esc(u)} 登录 ${names(xs.filter((x) => x.user === u).map((x) => x.n))}`)
      .join('，');
  const nowCan = (p, later) => {
    const xs = reach(p),
      it = later ? `${later}，${esc(p.n)} ` : `${esc(p.n)} 现在`;
    if (p.role === 'admin') return `${it}能登录所有机器，也能管理 hop。`;
    const soon = S.ms.filter((x) => x.s === 'inv' && can(p, x)).map((x) => x.n);
    if (!xs.length && soon.length)
      return `${it}还没有能登录的机器。${names(soon)} 接入后就能登录，公钥会自动装上。`;
    return xs.length ? `${it}能${asUser(xs)}。` : `${it}什么都登录不了。`;
  };
  const who = (x) => {
    const of = (v) => S.ps.filter((p) => via(p, x)[0] === v).map((p) => p.n);
    return [
      [of('admin'), '管理员'],
      [of('group'), `开放了分组 ${x.g}`],
      [of('machine'), '单独开放'],
    ].filter((w) => w[0].length);
  };
  const whoText = (x) =>
    who(x)
      .map(([n, why]) => `${esc(n.join('、'))}（${esc(why)}）`)
      .join('，');
  // 执行一次修改，得出谁多了、少了哪些机器，不再允许的登录当场断开
  const change = (f) => {
    const pairs = () => new Map(S.ps.flatMap((p) => reach(p).map((x) => [p.n + ' ' + x.n, [p.n, x.n]])));
    const a = pairs();
    f();
    const b = pairs(),
      gained = [...b].filter(([k]) => !a.has(k)).map((e) => e[1]),
      lost = [...a].filter(([k]) => !b.has(k)).map((e) => e[1]);
    let dropped = 0;
    for (const [p, n] of lost) {
      person(p)?.past.push(n);
      const x = S.ms.find((m) => m.n === n);
      for (const l of (x.logins || []).filter((l) => l[0] === p)) {
        dropped++;
        log('logout', n, p, { d: NOW - l[1], r: 'ungranted' });
      }
      x.logins = (x.logins || []).filter((l) => l[0] !== p);
    }
    return { gained, lost, dropped };
  };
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
  const ALERTS = { '': '10 分钟', '1h': '1 小时', '12h': '12 小时', '24h': '1 天', never: '' };
  const alertOf = (x) =>
    S.scene === 'nobell'
      ? 'hop 没有开启通知'
      : x.alert === 'never'
        ? '断开后不通知'
        : `断开 ${ALERTS[x.alert || '']}后通知`;
  const sshTo = (x) => (x.user === 'root' ? '' : x.user + '@') + x.n + '.hop';

  // ---- 小部件 ----
  const cmd = (c, o = {}) =>
    `<div class="cmd${o.big ? ' big' : ''}"><code>${esc(c)}</code><button data-do="copy" data-arg="${esc(c)}">复制</button></div>`;
  // 要到别处执行的命令，都写明在哪里执行
  const run = (where, c, o) => `<div class="run"><b>${where}</b>${cmd(c, o)}</div>`;
  const MINE = '在你自己的电脑上执行',
    THEIRS = '在机器上用 root 执行';
  const same = (...c) =>
    c.length ? `<p class="dim">命令行里是 ${c.map((x) => `<code>${esc(x)}</code>`).join('<br>再执行 ')}</p>` : '';
  // 这两条命令由 hop 里同一个函数生成，命令行显示的也是它们。of 是人名，或 --machine 机器
  const targets = (xs) => xs.map((x) => `${x.user}@${x.n}.hop`).join(' ');
  const installKeys = (of, xs) => `pub=$(ssh hop keys ${of}) && for m in ${targets(xs)}; do
  echo "$pub" | ssh $m 'while read -r k; do grep -qsxF "$k" ~/.ssh/authorized_keys || printf "\\n%s\\n" "$k" >> ~/.ssh/authorized_keys; done' && echo "$m 已装好" || echo "$m 没装上"
done`;
  const removeKeys = (ps, xs) => `for m in ${targets(xs)}; do
  ssh -n $m 'sed -i.hop "${ps.map((p) => `/ hop:${p.replace(/\./g, '\\.')}\\$/d`).join(';')}" ~/.ssh/authorized_keys && rm ~/.ssh/authorized_keys.hop' && echo "$m 已删除" || echo "$m 没删掉"
done`;
  const notNow = (xs) => {
    const o = xs.filter((x) => x.s !== 'up').map((x) => x.n);
    return o.length ? `<p class="dim">${names(o)} 现在登录不了，等能登录了再执行一次。</p>` : '';
  };
  const install = (of, xs) => run(MINE, installKeys(of, xs)) + notNow(xs);
  // 一次操作的结果：现在谁能登录、断开了几个登录、要补做什么。命令行的输出是同样的内容
  const result = (r) =>
    `<div class="done" role="status"><b>${r.title}</b>${r.say
      .filter(Boolean)
      .map((t) => `<p>${t}</p>`)
      .join('')}${
      r.add?.xs.length
        ? `<p><b>还要补装公钥。</b>机器上有了 ${esc(r.add.ps.join('、'))} 的公钥才能登录。可以重复执行，已经有的会跳过。</p>${install(r.add.of, r.add.xs)}`
        : ''
    }${r.later ? `<p class="dim">${r.later}</p>` : ''}${
      r.del?.xs.length
        ? `<p><b>还要删除公钥。</b>${esc(r.del.ps.join('、'))} 的公钥还留在${r.del.why || '机器'}上，在能直接访问到机器的网络里仍然可以登录。${r.del.also || ''}</p>${run(MINE, removeKeys(r.del.ps, r.del.xs))}${notNow(r.del.xs)}`
        : ''
    }</div>`;
  const droppedText = (n) => (n ? `${n} 个正在进行的登录已经断开。` : '');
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
    return `<div class="week">${[...Array(7).keys()]
      .filter((d) => (d + 1) * 24 > (x.from ?? 0))
      .map(
        (d) =>
          `<span>${d === 6 ? '今天' : `${DAY0 + d} 日 周${days[(3 + d) % 7]}`}</span>${strip(x, d * 24, d * 24 + 24, true)}`,
      )
      .join('')}
    <span></span><div class="hours">${[0, 6, 12, 18, 24].map((h) => `<span style="left:${(h / 24) * 100}%">${h} 点</span>`).join('')}</div></div>
    <div class="key"><span style="--k:var(--ink)">连着</span><span style="--k:var(--track)">离线</span>${x.bad.length ? '<span style="--k:var(--red)">连着，但登录不了</span>' : ''}</div>
    ${o.list.length ? `<details class="dim" style="margin-top:8px"><summary>${o.text}</summary><ul class="plain">${o.list.map((s) => `<li>${when(s.a)} 到 ${s.b >= NOW ? '现在' : when(s.b)}，${NAME[s.c]} ${span(s.b - s.a)}</li>`).join('')}</ul></details>` : `<p class="dim">${o.text}</p>`}`;
  };

  // ---- 机器列表 ----
  const isUp = (x) => x.s === 'up';
  const PICKS = {
    use: ['全部', (x) => x.s !== 'dead'],
    up: ['能登录', isUp],
    no: ['不能登录', (x) => x.s !== 'dead' && !isUp(x)],
    dead: ['已吊销', (x) => x.s === 'dead'],
  };
  const row = (x) => {
    const boss = admin();
    const extra = [
      boss && x.logins?.length ? x.logins.map((l) => l[0]).join('、') + ' 在登录' : '',
      !boss && x.logins?.some((l) => l[0] === S.me) ? '你在登录' : '',
      x.soon && x.s !== 'dead' ? x.soon : '',
    ]
      .filter(Boolean)
      .join('，');
    return `<a class="row cols" href="#" data-do="sel" data-arg="${esc(x.n)}" aria-current="${S.mode !== 'new' && x.n === S.sel}">
    <span><b><i class="dot ${x.s}"></i>${esc(x.n)}</b>${boss ? `<small class="one">${esc(x.note || x.os || x.addr || '没有备注')}</small>` : ''}</span>
    <span>${boss && x.on ? strip(x, 0, NOW) : ''}<small>${stateOf(x)}${timeOf(x) ? '，' + timeOf(x) : ''}</small>${x.badkey && x.s !== 'dead' ? '<small><em>主机密钥和接入时不同</em></small>' : ''}${extra ? `<small>${esc(extra)}</small>` : ''}</span></a>`;
  };
  const rows = () => {
    const q = S.q.trim().toLowerCase(),
      hit = mine().filter(
        (x) =>
          PICKS[S.pick][1](x) &&
          (!q || (admin() ? [x.n, x.note, x.host, x.addr, x.g] : [x.n, x.g]).join(' ').toLowerCase().includes(q)),
      );
    if (!hit.length)
      return `<p class="none">${q ? `没有找到“${esc(S.q.trim())}”。可以按名字${admin() ? '、备注、主机名、地址' : ''}或分组查找。` : `没有${PICKS[S.pick][0]}的机器。`}</p>`;
    const wait = hit.filter((x) => x.s === 'wait'),
      rest = hit.filter((x) => x.s !== 'wait');
    const groups = [...new Set(rest.map((x) => x.g))].sort((a, b) => !a - !b);
    const axis =
      admin() && rest.some((x) => x.on)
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
    () => `<div class="list"><div class="tools"><input id="q" type="search" value="${esc(S.q)}" placeholder="查找机器" aria-label="查找机器">${admin() ? '<a class="btn pri" href="#" data-do="new">接入新机器</a>' : ''}</div>
  <div class="pick">${Object.entries(PICKS)
    .filter(([k]) => admin() || k !== 'dead')
    .map(
      ([k, [t, f]]) =>
        `<a href="#" data-do="pick" data-arg="${k}" aria-current="${S.pick === k}">${t} ${mine().filter(f).length}</a>`,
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
  const userField = (v, why) =>
    `<label>登录这台机器用哪个用户<small>${why}</small><input data-form="user" value="${esc(v)}" placeholder="root" autocomplete="off" autocapitalize="none" spellcheck="false"></label>`;
  // 换分组会改变谁能登录，保存之前就写出来
  const effect = () => {
    const g = S.form.g.trim();
    if (S.mode === 'new')
      return `<p class="dim">接入后能登录的：${whoText({ n: S.form.n.trim(), g, s: 'wait' })}。</p>`;
    const x = cur();
    if (g === x.g) return '';
    const get = [],
      lose = [];
    for (const p of S.ps) {
      const a = can(p, x),
        b = can(p, { ...x, g });
      if (b && !a) get.push(p.n);
      if (a && !b) lose.push(p.n);
    }
    const busy = x.logins?.some((l) => lose.includes(l[0]));
    return `<p>${get.length ? `保存后，<b>${esc(get.join('、'))} 也能登录</b>这台机器。` : ''}${lose.length ? `保存后，<b>${esc(lose.join('、'))} 不能再登录</b>这台机器${busy ? '，正在进行的登录会立刻断开' : ''}。` : ''}${get.length || lose.length ? '' : '换分组不影响谁能登录。'}</p>`;
  };
  const target = (a) => {
    const [, h, p] = a.trim().match(/^(.*?)(?::(\d+))?$/);
    return { h: h || '地址', p: p === '22' ? '' : p || '' };
  };
  const fetchKeys = (f) => {
    const { h, p } = target(f.addr);
    return `ssh ${p ? `-p ${p} ` : ''}${f.user.trim() || 'root'}@${h} 'cat /etc/ssh/ssh_host_*_key.pub'`;
  };
  const addLine = (f) =>
    `${fetchKeys(f)} | ` +
    inviteLine(f)
      .replace('hop invite', 'hop add')
      .replace(/^(ssh hop add \S+)/, `$1 ${f.addr.trim() || '地址'}`);
  const line = (f) => (f.how === 'direct' ? same(addLine(f)) : same(inviteLine(f)));
  const newForm = () => {
    const f = S.form,
      direct = f.how === 'direct',
      busy = S.busy === 'add';
    const pick = (v, t, why) =>
      `<label class="choice"><input type="radio" name="how" data-how="${v}"${f.how === v ? ' checked' : ''}><span>${t}<small>${why}</small></span></label>`;
    return `<a class="back" href="#" data-do="close">‹ 全部机器</a><h2>接入新机器</h2>
  <form data-submit="${direct ? 'add' : 'invite'}" novalidate>
  <fieldset><legend>hop 能直接连到这台机器吗？</legend>
  ${pick('dial', '不能，或者不确定', '机器在内网，外面连不进去。在机器上执行一条命令，让它自己连到 hop')}
  ${pick('direct', '能', '机器有公网地址，或者和 hop 在同一个内网。不用在机器上执行命令')}</fieldset>
  ${direct ? '' : '<p class="dim">机器要能访问外网，系统是带 systemd 的 Linux。</p>'}
  <label>名字<small>以后用 <code>ssh 名字.hop</code> 登录，接入后不能改</small><input data-form="n" value="${esc(f.n)}" placeholder="例如 ${direct ? 'cloud-3' : 'vendor-d'}" autocomplete="off" autocapitalize="none" spellcheck="false" maxlength="40"${bad('n')}></label>${fail('n')}
  ${
    direct
      ? `<label>地址<small>域名或 IP。端口不是 22 时写在后面，例如 <code>192.0.2.31:2222</code></small><input data-form="addr" value="${esc(f.addr)}" placeholder="例如 cloud-3.example.com" autocomplete="off" autocapitalize="none" spellcheck="false"${bad('addr')}></label>${fail('addr')}
  ${userField(f.user, '一般是 root。机器禁止 root 登录时，填一个能登录的用户')}
  <label for="hostkey">主机公钥<small>hop 用它确认连到的就是这台机器，不是别人冒充的。用你平时登录这台机器的办法取来：</small></label>
  <div id="fetch">${run(MINE, fetchKeys(f))}</div>
  <textarea id="hostkey" data-form="key" placeholder="把上面命令输出的几行都粘贴到这里" spellcheck="false" style="margin-top:12px"${bad('key')}>${esc(f.key)}</textarea>${fail('key')}`
      : ''
  }
  ${groupField(f.g)}<div id="eff">${effect()}</div>${untilField(f.u)}${noteField(f.note)}
  ${direct ? '' : userField(f.user, '一般是 root。对方的机器禁止 root 登录时，填一个能登录的用户')}
  ${fail('all')}<div class="acts"><button class="pri"${busy ? ' disabled' : ''}>${direct ? (busy ? `正在连接 ${esc(target(f.addr).h)}…` : '连接并加入') : '生成接入命令'}</button><button type="button" data-do="close">取消</button></div>
  <div id="line">${line(f)}</div></form>`;
  };
  const alertField = (v) =>
    S.scene === 'nobell'
      ? ''
      : `<label>断开多久才通知<small>离线，或者登录服务没响应，满这么久才发通知。每晚固定关机的机器选 12 小时：平时不打扰，早上没开机仍然会知道</small><select data-form="alert">${Object.entries(
          ALERTS,
        )
          .map(
            ([k, t]) =>
              `<option value="${k}"${k === (v || '') ? ' selected' : ''}>${k === 'never' ? '不通知' : t + (k ? '' : '（默认）')}</option>`,
          )
          .join('')}</select></label>`;
  const editForm = (x) => {
    const f = S.form,
      busy = S.busy === 'add';
    return `<section><h3>修改资料</h3><form data-submit="edit" novalidate>${groupField(f.g)}<div id="eff">${effect()}</div>${
      x.direct
        ? `<label>地址<small>hop 会先连一次，主机公钥和加入时一样才保存。重装过系统的机器公钥会变，要吊销后重新加入</small><input data-form="addr" value="${esc(f.addr)}" autocomplete="off" autocapitalize="none" spellcheck="false"${bad('addr')}></label>${fail('addr')}`
        : ''
    }${untilField(f.u)}${noteField(f.note)}${alertField(f.alert)}
  ${fail('all')}<div class="acts"><button class="pri"${busy ? ' disabled' : ''}>${busy ? `正在连接 ${esc(target(f.addr).h)}…` : '保存'}</button><button type="button" data-do="noedit">取消</button></div></form></section>`;
  };
  const invitation = (x) => `curl -fsSL https://${HOST}/install.sh | bash -s -- ${S.fresh[x.n]}`;
  const letter = (x) =>
    `请在要接入的机器上，用 root 执行下面这条命令：\n\n${invitation(x)}\n\n执行完，屏幕上会显示一个 16 位的核对码，请把它发给我。\n这条命令 24 小时内有效，只能用一次。`;

  const about = (x) => {
    const boss = admin();
    return `<section><div class="who"><h3>资料</h3>${x.s === 'dead' || !boss ? '' : '<button class="small" data-do="edit">修改</button>'}</div><dl>
  <dt>分组</dt><dd>${esc(x.g || '没有分组')}</dd>${boss && x.note ? `<dt>备注</dt><dd>${esc(x.note)}</dd>` : ''}<dt>到期</dt><dd>${x.until ? `${x.until} 结束时${boss ? '自动吊销' : '停用'}` : '一直有效'}</dd>
  <dt>登录用户</dt><dd>${esc(x.user)}</dd>${
    boss
      ? `${x.direct ? `<dt>地址</dt><dd>${esc(x.addr)}，由 hop 直接连接</dd>` : ''}${x.os ? `<dt>系统</dt><dd>${esc(x.os)}</dd><dt>主机名</dt><dd>${esc(x.host)}</dd><dt>来源地址</dt><dd>${x.ip}</dd>` : ''}${x.at ? `<dt>${x.direct ? '加入' : '接入'}时间</dt><dd>${x.at}</dd><dt>通知</dt><dd>${alertOf(x)}</dd>` : ''}`
      : ''
  }</dl></section>`;
  };
  // 谁能登录这台机器、凭什么。点成员的名字去改权限
  const whoSection = (x, title = '谁能登录') =>
    `<section><h3>${title}</h3><ul class="plain list-who">${who(x)
      .map(
        ([ns, why]) =>
          `<li><span>${ns.map((n) => (person(n).role === 'admin' ? esc(n) : `<a href="#" data-do="access" data-arg="${esc(n)}">${esc(n)}</a>`)).join('、')}</span><span class="dim">${esc(why)}</span></li>`,
      )
      .join('')}</ul><p class="dim">要增减，到<a href="#" data-do="page" data-arg="p">人员</a>里改这个人的权限。</p>${
      ['up', 'mute', 'off', 'conn'].includes(x.s)
        ? `<details><summary>名单里有人却登录不了？</summary><p>多半是机器上还没有这个人的公钥。下面的命令把名单里所有人的公钥补装上去，已经有的会跳过。</p>${install('--machine ' + x.n, [x])}</details>`
        : ''
    }</section>`;
  const recent = (x) => {
    const e = S.ev.filter((e) => e[2] === x.n).slice(0, 5);
    return e.length
      ? `<section><div class="who"><h3>最近的记录</h3><a class="dim" href="#" data-do="logof" data-arg="${esc(x.n)}">这台机器的全部记录</a></div><ul class="plain">${e.map((e) => `<li class="ev"><time>${when(e[0])}</time><span>${esc(sentence(e))}</span></li>`).join('')}</ul></section>`
      : '';
  };
  // 单独开放跟着这台机器走，吊销或拒绝之后就没有了；按分组开放的不受影响
  const loses = (x) => {
    const ps = S.ps.filter((p) => p.machines.includes(x.n)).map((p) => p.n);
    return ps.length
      ? `<p>单独开放给 ${esc(ps.join('、'))} 的授权也会去掉，用同一个名字${x.direct ? '重新加入' : '重新接入'}后要再开放。</p>`
      : '';
  };
  const ungrantAll = (x) => {
    for (const p of S.ps) p.machines = p.machines.filter((m) => m !== x.n);
  };
  const killer = (x) => {
    const again = x.direct ? '重新加入' : '重新接入';
    const word = x.s === 'inv' ? '作废这条命令' : '吊销这台机器';
    if (S.ask !== 'revoke')
      return `<section><button class="warn" data-do="ask" data-arg="revoke">${word}</button></section>`;
    return x.s === 'inv'
      ? `<section><h3>作废 ${esc(x.n)} 的接入命令？</h3><p>对方再执行这条命令会失败。以后可以用同一个名字重新接入。</p>${fail('revoke')}<div class="acts"><button class="warn pri" data-do="revoke">作废</button><button data-do="noask">取消</button></div>${same('ssh hop revoke ' + x.n)}</section>`
      : `<section><h3>吊销 ${esc(x.n)}？</h3><p>它会立刻断开${x.logins?.length ? `，${esc(x.logins.map((l) => l[0]).join('、'))} 正在进行的登录也会断开` : ''}，之后${x.direct ? 'hop 不再连接它' : '不能再连上来'}。这一步不能撤销，要再用这台机器，得${again}。</p>${loses(x)}${x.direct ? '<p>吊销只管经过 hop 的登录。机器上还留着大家的公钥，能直接访问到它的人仍然可以登录。</p>' : ''}${fail('revoke')}<div class="acts"><button class="warn pri" data-do="revoke">吊销</button><button data-do="noask">取消</button></div>${same('ssh hop revoke ' + x.n)}</section>`;
  };
  const detail = () => {
    const x = cur();
    if (!x)
      return `<a class="back" href="#" data-do="close">‹ 全部机器</a><h2>${esc(S.sel)}</h2><p>没有叫 ${esc(S.sel)} 的机器${admin() ? '。' : '，或者没有开放给你。需要登录它的话，请管理员开放。'}</p>`;
    const head = `<a class="back" href="#" data-do="close">‹ 全部机器</a><h2>${esc(x.n)}</h2><p class="state"><i class="dot ${x.s}"></i><b>${stateOf(x)}</b>${timeOf(x) ? '，' + timeOf(x) : ''}</p>${S.res ? result(S.res) : ''}${S.done ? `<p class="done" role="status">${esc(S.done)}</p>` : ''}`;
    if (!admin()) return head + memberDetail(x);
    if (S.mode === 'edit') return head + editForm(x);

    if (x.s === 'inv') {
      if (S.fresh[x.n])
        return (
          head +
          `<section><h3>把这条命令发给对方</h3>${run(THEIRS, invitation(x))}<div class="acts" style="margin-top:12px"><button data-do="copy" data-arg="${esc(letter(x))}">连同说明一起复制</button></div>
      <p>24 小时内有效，只能用一次。<b>命令只显示这一次</b>，离开这个页面后要重新生成。</p></section>
      <section><h3>接下来</h3><ol><li>对方执行后，机器上会显示一个核对码。</li><li>这个页面会自动变成核对页面，把对方发来的核对码填进去。</li><li>对上了，机器约 10 秒后自动连上。</li></ol></section>${whoSection(x, '接入后谁能登录')}${about(x)}${killer(x)}`
        );
      return (
        head +
        `<section><p>${x.due ? '命令已经生成过，还没有机器执行。命令只在生成时显示一次，找不到了可以重新生成，旧的那条会作废。' : '24 小时内没有机器执行这条命令，它已经失效。重新生成一条发给对方。'}</p>${fail('again')}<div class="acts"><button class="${x.due ? '' : 'pri'}" data-do="again">重新生成接入命令</button></div></section>${whoSection(x, '接入后谁能登录')}${about(x)}${killer(x)}`
      );
    }
    if (x.s === 'wait')
      return (
        head +
        `<section><h3>填对方发来的核对码</h3><p>执行命令的那台机器，屏幕上会显示 16 位核对码。由 hop 比对，对上了才放行。</p>
      <form data-submit="confirm" novalidate><input class="code" id="code" aria-label="对方发来的核对码" value="${esc(S.typed)}" placeholder="XXXX-XXXX-XXXX-XXXX" autocomplete="off" autocapitalize="characters" spellcheck="false" style="margin-top:12px"${bad('code')}>${fail('code')}
      <div class="acts"><button class="pri">核对并允许接入</button>${S.ask === 'refuse' ? '' : '<button type="button" class="warn" data-do="ask" data-arg="refuse">不是要接入的机器</button>'}</div></form>
      ${S.ask === 'refuse' ? `<div class="alert"><b>拒绝这台机器？</b><p>它的密钥会永久作废。要接入正确的机器，重新生成一条命令。</p>${loses(x)}${fail('refuse')}<div class="acts"><button class="warn pri" data-do="refuse">拒绝</button><button data-do="noask">取消</button></div></div>` : ''}
      ${same(`ssh hop confirm ${x.n} 核对码`)}</section>
      <section><h3>执行命令的机器</h3><dl><dt>主机名</dt><dd>${esc(x.host)}</dd><dt>系统</dt><dd>${esc(x.os)}</dd><dt>来源地址</dt><dd>${x.ip}</dd></dl><p class="dim">这几项是机器自己报的，只能参考，以核对码为准。</p></section>${whoSection(x, '放行后谁能登录')}`
      );
    if (x.s === 'dead')
      return (
        head +
        `<section><p>${esc(x.why)}。${x.direct ? 'hop 不再连接它' : '它的密钥已经永久作废，不能再连上来'}。</p><div class="acts"><button class="pri" data-do="reuse">用这个名字重新${x.direct ? '加入' : '接入'}</button></div></section>${recent(x)}`
      );

    const help =
      {
        mute: x.refused
          ? '<p>短时间内有人多次登录失败，机器的 sshd 暂时拒绝所有经 hop 的登录，最长 10 分钟后自动恢复，不用处理。反复出现的话，多半是有人在用这台机器上没有的公钥反复尝试。</p>'
          : `<p>${x.direct ? 'hop 能访问到这台机器' : '机器和 hop 之间的连接正常'}，但机器上的 sshd 没有回应，所以登录不了。请能接触到机器的人检查 sshd 是否在运行。</p>`,
        off: x.direct
          ? `<p>hop 连不上 ${esc(x.addr)}。可能是机器关机、断网，或者防火墙不让 hop 访问这个端口。</p><p>有人登录或者点“立刻检查”，hop 都会马上再连一次，连得上就当场恢复。</p>`
          : x.never
            ? '<p>通常 10 秒内会连上，页面会自动更新。超过 1 分钟还没连上，用下面的命令查原因：</p>' +
              run(THEIRS, `curl -fsSL https://${HOST}/install.sh | bash -s -- --check`)
            : '<p>可能是关机、断网，或者机器访问不了 hop。恢复之后会自己连上，不用重新接入。机器开着却一直离线，用下面的命令查原因：</p>' +
              run(THEIRS, `curl -fsSL https://${HOST}/install.sh | bash -s -- --check`),
        conn: '',
      }[x.s] ?? cmd('ssh ' + sshTo(x), { big: true });
    const key = x.badkey
      ? `<div class="alert"><b>主机密钥和${x.direct ? '加入' : '接入'}时不同</b><p>对方重装过系统或换了机器，就会这样；也可能是有人冒充。先向对方问清楚：确实重装过，就吊销它，再用同一个名字重新${x.direct ? '加入' : '接入'}；说不清楚，就不要登录。</p></div>`
      : '';
    const checked =
      x.s === 'up' || x.s === 'mute' || (x.s === 'off' && x.direct)
        ? `<p class="dim">${x.check ? `${x.check} 分钟前` : '刚刚'}检查过${x.direct ? `，每 ${x.s === 'up' ? 5 : 1} 分钟一次` : '登录服务'}。<button class="link" data-do="check"${S.busy === 'check' ? ' disabled' : ''}>${S.busy === 'check' ? '正在检查…' : '立刻检查'}</button></p>${fail('check')}`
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
      whoSection(x) +
      about(x) +
      recent(x) +
      killer(x)
    );
  };
  // 成员看到的一台机器：怎么登录、出了什么问题、自己的登录。没有别人的名字，也没有修改类的按钮
  const memberDetail = (x) => {
    const help =
      {
        mute: `<p>${x.refused ? '短时间内有人多次登录失败，机器暂时拒绝所有经 hop 的登录，最长 10 分钟后自动恢复。' : '机器连着，但它的登录服务没有回应。一直没恢复，就告诉管理员。'}</p>`,
        off: '<p>可能是关机或断网，恢复后会自动连上。一直没恢复，就告诉管理员。</p>',
        conn: '',
      }[x.s] ?? cmd('ssh ' + sshTo(x), { big: true });
    const key = x.badkey
      ? '<div class="alert"><b>先不要登录</b><p>这台机器的主机密钥和登记时不同，可能重装过系统，也可能是有人冒充。请管理员确认之后再登录。</p></div>'
      : '';
    const me = (x.logins || []).filter((l) => l[0] === S.me);
    return `${key}${help}${x.s === 'off' && !x.direct ? '' : `<p class="dim">${x.check ? `${x.check} 分钟前检查过。` : ''}<button class="link" data-do="check"${S.busy === 'check' ? ' disabled' : ''}>${S.busy === 'check' ? '正在检查…' : '立刻检查'}</button></p>${fail('check')}`}
    ${me.length ? `<section><h3>你正在登录</h3><ul class="plain">${me.map((l) => `<li>${when(l[1])} 起</li>`).join('')}</ul></section>` : ''}${about(x)}`;
  };
  const machines = () => {
    if (!admin() && !mine().length)
      return `<div class="page"><h1>还没有开放给你的机器</h1><p>你已经加入 hop，名字是 <b>${esc(S.me)}</b>。请管理员给你开放要用的机器，开放之后会自动出现在这里。</p></div>`;
    if (!S.ms.length && S.mode !== 'new')
      return `<div class="page"><h1>还没有机器</h1><p>接入第一台只要三步：</p><ol><li>给它起个名字，生成一条接入命令。</li><li>请能操作那台机器的人用 root 执行，再把屏幕上的核对码发给你。</li><li>把核对码填进来。对上之后，就能用 <code>ssh 名字.hop</code> 登录。</li></ol><p>hop 能直接连到的机器，填地址就能加入，不用在机器上执行命令。</p><div class="acts"><button class="pri" data-do="new">接入第一台机器</button></div></div>`;
    if (!S.ms.length) return `<div class="page" style="max-width:560px">${newForm()}</div>`;
    return `<div class="two${S.open ? ' open' : ''}">${list()}<div class="side">${S.mode === 'new' ? newForm() : detail()}</div></div>`;
  };

  // ---- 人员 ----
  // 勾选之后这个人会变成什么样，和原来差哪些
  const planned = (p) => {
    const a = S.acc,
      boss = a.role === 'admin',
      q = { ...p, role: a.role, groups: boss ? [] : a.groups, machines: boss ? [] : a.machines };
    const less = (x, y) => x.filter((v) => !y.includes(v));
    return {
      q,
      role: p.role !== a.role,
      addG: less(q.groups, p.groups),
      delG: boss ? [] : less(p.groups, q.groups),
      addM: less(q.machines, p.machines),
      delM: boss ? [] : less(p.machines, q.machines),
      get: less(reach(q), reach(p)),
      lose: less(reach(p), reach(q)),
    };
  };
  const flags = (g, m) => g.map((x) => ` --group ${x}`).join('') + m.map((x) => ` --machine ${x}`).join('');
  const newcomer = () => ({ n: S.person.n.trim() || '名字', role: 'member', groups: [], machines: [], past: [] });
  const accessLines = (p, d) =>
    S.mode === 'person'
      ? [`ssh hop person add ${p.n}${S.acc.role === 'admin' ? ' --admin' : flags(d.addG, d.addM)} < 公钥文件`]
      : [
          // 分两条执行，中间会把仍然允许的登录也断开
          d.role && `ssh hop person set ${p.n} --${S.acc.role}${flags(d.addG, d.addM)}`,
          !d.role && (d.addG.length || d.addM.length) && `ssh hop grant ${p.n}${flags(d.addG, d.addM)}`,
          (d.delG.length || d.delM.length) && `ssh hop ungrant ${p.n}${flags(d.delG, d.delM)}`,
        ].filter(Boolean);
  const summary = (p) => {
    const d = planned(p),
      isNew = S.mode === 'person',
      list = (xs) => names(xs.map((x) => x.n)),
      cut = d.lose.filter((x) => x.logins?.some((l) => l[0] === p.n));
    return `<div class="sum"><p>${nowCan(d.q, isNew ? '加入后' : '保存后')}</p>${
      isNew
        ? ''
        : `${d.get.length && d.q.role === 'member' ? `<p>比现在多了 <b>${list(d.get)}</b>。</p>` : ''}${d.lose.length ? `<p>比现在少了 <b>${list(d.lose)}</b>${cut.length ? `，在 ${list(cut)} 上正在进行的登录会立刻断开` : ''}。</p>` : ''}${d.role && d.q.role === 'member' ? '<p>打开着的网页里，管理类的页面和按钮会马上消失。</p>' : ''}`
    }</div>${same(...accessLines(p, d))}`;
  };
  // 选管理员还是成员；成员再勾选分组和单台机器
  const picker = () => {
    const a = S.acc,
      use = S.ms.filter((x) => x.s !== 'dead'),
      groups = [...new Set([...use.map((x) => x.g).filter(Boolean), ...a.groups])];
    const role = (v, t, why) =>
      `<label class="choice"><input type="radio" name="role" data-role="${v}"${a.role === v ? ' checked' : ''}><span>${t}<small>${why}</small></span></label>`;
    const one = (x, all) =>
      `<label class="tick"><input type="checkbox" data-one="${esc(x.n)}"${all || a.machines.includes(x.n) ? ' checked' : ''}${all ? ' disabled' : ''}><span>${esc(x.n)}${x.s === 'inv' ? ' <span class="dim">还没接入</span>' : ''}</span></label>`;
    const group = (g) => {
      const all = a.groups.includes(g);
      return `<div><label class="tick"><input type="checkbox" data-grp="${esc(g)}"${all ? ' checked' : ''}><span><b>${esc(g)}</b> <small>整个分组，包括以后加入的机器</small></span></label><div class="ones">${use
        .filter((x) => x.g === g)
        .map((x) => one(x, all))
        .join('')}</div></div>`;
    };
    const loose = use.filter((x) => !x.g);
    return `<fieldset><legend>是哪一种人</legend>
    ${role('member', '成员', '只能登录下面勾选的机器，也只看得到这些')}
    ${role('admin', '管理员', '能登录所有机器，也能接入、吊销机器和增减人员。只给完全信任的人')}</fieldset>
    ${a.role === 'admin' ? '' : `<fieldset><legend>能登录哪些机器</legend><div class="grants">${groups.map(group).join('')}${loose.length ? `<div><p class="dim" style="margin:8px 0 0">没有分组的机器</p><div class="ones top0">${loose.map((x) => one(x, false)).join('')}</div></div>` : ''}${use.length ? '' : '<div><p class="dim">还没有机器。接入之后再来开放。</p></div>'}</div></fieldset>`}`;
  };
  const personForm = () => {
    const to = S.mode === 'key' ? S.sel2 : '';
    return `<form data-submit="person" novalidate style="max-width:680px">
  ${to ? `<h1>给 ${esc(to)} 加一把公钥</h1>` : `<h1>加人</h1><label>名字<input data-person="n" value="${esc(S.person.n)}" autocomplete="off" spellcheck="false"${bad('n')}></label>${fail('n')}`}
  <label>公钥<small>请${to === S.me ? '在要用的电脑上' : '对方在自己的电脑上'}执行 <code>cat ~/.ssh/id_ed25519.pub</code>，把输出的那一行粘贴到这里</small><textarea data-person="k" placeholder="ssh-ed25519 AAAA…" spellcheck="false"${bad('k')}>${esc(S.person.k)}</textarea></label>${fail('k')}
  ${to ? '' : `${picker()}<div id="sum">${summary(newcomer())}</div>`}
  ${fail('all')}<div class="acts"><button class="pri">${to ? '加上这把公钥' : '加入'}</button><button type="button" data-do="closeperson">取消</button></div></form>`;
  };
  const accessForm = () => {
    const p = person(S.sel2),
      lose = planned(p).lose.length,
      xs = reach(p);
    return `<form data-submit="access" novalidate style="max-width:680px"><h1>${esc(p.n)} 的权限</h1>${picker()}<div id="sum">${summary(p)}</div>
  ${fail('all')}<div class="acts"><button class="pri${lose ? ' warn' : ''}">${lose ? '收回并保存' : '保存'}</button><button type="button" data-do="closeperson">取消</button></div></form>
  ${xs.length ? `<details style="max-width:680px;margin-top:28px;border-top:1px solid var(--line);padding-top:18px"><summary>${esc(p.n)} 登录不了其中某一台？</summary><p>多半是那台机器上还没有 ${esc(p.n)} 的公钥。下面的命令补装到 ${esc(p.n)} 现在能登录的所有机器上，已经有的会跳过。</p>${install(p.n, xs)}</details>` : ''}`;
  };
  const reachList = (p) => {
    if (p.role === 'admin') return '<li>所有机器</li>';
    const inGroup = (g) =>
      reach(p)
        .filter((x) => x.g === g)
        .map((x) => x.n);
    return (
      p.groups
        .map(
          (g) =>
            `<li>分组 ${esc(g)}<br><span class="dim">${inGroup(g).length ? names(inGroup(g)) : '现在没有机器'}</span></li>`,
        )
        .join('') + p.machines.map((m) => `<li>${esc(m)}<br><span class="dim">单独开放</span></li>`).join('') ||
      '<li>还没有开放任何机器</li>'
    );
  };
  const people = () => {
    if (S.mode === 'person' || S.mode === 'key') return `<div class="page">${personForm()}</div>`;
    if (S.mode === 'access') return `<div class="page">${accessForm()}</div>`;
    return `<div class="page"><div class="who"><h1>人员</h1><button class="pri" data-do="addperson">加人</button></div>
    <p>管理员能登录所有机器，也能接入、吊销机器和增减人员。成员只能登录开放给自己的机器，也只看得到这些。</p>${S.res ? result(S.res) : ''}
    <div class="folks">${S.ps
      .map(
        (
          p,
        ) => `<div class="person wide4"><div><h3>${esc(p.n)}</h3><p class="role">${ROLE[p.role]}</p><span class="dim">${p.n === S.me ? '这是你' : `${p.at} 加入`}</span></div>
      <div><span class="dim">能登录</span><ul class="plain">${reachList(p)}</ul></div>
      <div><span class="dim">公钥</span><ul class="plain">${p.keys.map((k) => `<li>${esc(k[2] || '没有注释的公钥')}<br><span class="dim">${k[0]}，<code>${k[1]}</code>，${k[3] === '正在使用' ? '正在使用' : k[3] ? k[3] + ' 用过' : '还没用过'}</span></li>`).join('')}</ul></div>
      <div class="acts">${p.n === S.me ? '' : `<button class="small" data-do="access" data-arg="${esc(p.n)}">改权限</button>`}<button class="small" data-do="addkey" data-arg="${esc(p.n)}">加公钥</button>${p.n === S.me ? '' : `<button class="small warn" data-do="ask" data-arg="rm:${esc(p.n)}">移除</button>`}</div>
      ${S.ask === 'rm:' + p.n ? `<div class="alert wide"><b>移除 ${esc(p.n)}？</b><p>${esc(p.n)} 正在进行的登录会立刻断开，打开的网页也会退出，之后不能再使用 hop。</p>${fail('rm')}<div class="acts"><button class="warn pri" data-do="rm" data-arg="${esc(p.n)}">移除</button><button data-do="noask">取消</button></div>${same('ssh hop person rm ' + p.n)}</div>` : ''}</div>`,
      )
      .join('')}</div></div>`;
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
    return `<div class="page"><h1>记录</h1><p>谁在什么时候登录了哪台机器、多久，以及机器的接入和上下线、权限的变化。登录后输入的内容 hop 看不到，也没有记录。保留一年。</p>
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
  <ol><li>请 hop 的管理员把你的公钥加进来。查看公钥：<code>cat ~/.ssh/id_ed25519.pub</code></li><li>把这一段加到 <code>~/.ssh/config</code>：${cmd(SSHCONF)}</li>
  <li>执行 <code>ssh hop web</code>。第一次连接时 ssh 会让你确认指纹，应该是：${cmd('SHA256:Jx4nB0rTqvE1mYh7sWc2KpZd9uLfA6gQo3iXeR8tN5M')}</li>
  <li>取回机器的主机密钥，第一次登录就不会提示“无法确认真实性”。以后多了新机器，再执行一次：${cmd('ssh hop known-hosts > ~/.ssh/known_hosts.hop')}</li></ol></details></div>`;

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
            : S.mode === 'access'
              ? '/people/access?name=' + S.sel2
              : '/people'
          : S.page === 'e'
            ? '/log' + (S.f.m ? '?machine=' + S.f.m : '')
            : S.mode === 'new'
              ? '/new' + (S.form.how === 'direct' ? '?how=direct' : '')
              : S.open && S.sel
                ? '/m/' + S.sel
                : '/';
  // 通知发不出去，或者刚发了一条测试通知
  const bell = () => {
    if (!admin()) return '';
    const again = `<button class="small" data-do="bell"${S.busy === 'bell' ? ' disabled' : ''}>${S.busy === 'bell' ? '正在发…' : '发一条测试通知'}</button>`;
    if (S.bell === 'sent')
      return '<div class="bell" role="status"><p><b>测试通知已经发出，</b>看看手机收到没有。</p><button class="small" data-do="nobell">知道了</button></div>';
    if (S.scene === 'bellbad')
      return `<div class="bell bad" role="alert"><p><b>通知从今天 12:40 起一直发不出去。</b>${S.bell === 'bad' ? '刚才又试了一次，还是不行：' : '原因：'}通知服务器没有回应。修好之前，机器出了问题你收不到通知。</p>${again}</div>`;
    return S.busy === 'bell' ? '<div class="bell" role="status"><p>正在发测试通知…</p></div>' : '';
  };
  const shell = (body) => `<div class="top"><a class="logo" href="#" data-do="page" data-arg="m">hop</a>${
    admin()
      ? `<nav aria-label="主导航">${[
          ['m', '机器'],
          ['p', '人员'],
          ['e', '记录'],
        ]
          .map(
            ([k, t]) =>
              `<a href="#" data-do="page" data-arg="${k}"${S.page === k ? ' aria-current="page"' : ''}>${t}</a>`,
          )
          .join('')}</nav>`
      : ''
  }
  <details class="me"><summary>${esc(S.me)}</summary><div>${admin() ? (S.scene === 'nobell' ? '<p class="dim">没有开启通知，机器断开时不会告诉你。由部署 hop 的人在启动参数里设置。</p>' : '<button data-do="bell">发一条测试通知</button>') : ''}<button data-do="logout">退出登录</button><button data-do="logout">退出所有浏览器</button></div></details></div>
  ${S.scene === 'down' ? '<p class="lost" role="alert">连不上 hop，正在重试。下面是 14:58 的情况，可能已经变了。</p>' : ''}${bell()}<div${S.scene === 'down' ? ' class="stale"' : ''}>${body}</div>`;
  const denied = () =>
    '<div class="page"><h1>这个页面只有管理员能打开</h1><p>你是成员，能登录开放给你的机器。</p><div class="acts"><button class="pri" data-do="page" data-arg="m">看我能登录的机器</button></div></div>';
  const ctx = () => {
    const x = cur();
    if (S.scene === 'login')
      return '终端里执行 <code>ssh hop web</code>，会显示：<code>https://hop.example.com/login#M7RD-4KQX-…</code>“5 分钟内有效，只能用一次”。<button data-do="enter">假装打开了链接</button>';
    if (loggedOut()) return '<button data-do="enter">假装重新登录了</button>';
    if (S.scene === 'fail') return '这种情况下，每个操作都会失败。随便试一个，比如“立刻检查”或“吊销”。';
    if (S.scene === 'down') return '这种情况下，所有按钮都不能用，恢复后页面自己变回来。';
    if (!admin()) {
      if (S.page !== 'm') return '';
      return `${x ? `<button data-do="takeaway">假装管理员收回了${via(person(S.me), x)[0] === 'group' ? `分组 ${esc(x.g)}` : ` ${esc(x.n)}`}</button>` : ''}<button data-do="page" data-arg="p">假装打开了人员页的地址</button>`;
    }
    if (S.page === 'm' && S.mode === 'new' && S.form.how === 'direct')
      return '<button data-do="fill" data-arg="ok">假装填好并粘贴了主机公钥</button><button data-do="fill" data-arg="other">假装粘贴了别的机器的公钥</button><button data-do="fill" data-arg="far">假装地址写错了</button><button data-do="fill" data-arg="priv">假装误粘了私钥</button>';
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
      : shell(S.page === 'm' ? machines() : !admin() ? denied() : S.page === 'p' ? people() : records());
    $('#ctx').innerHTML = ctx();
    $('#addr').textContent = 'https://' + HOST + path();
    $('#d-scene').value = S.scene;
    $('#d-me').value = S.me;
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
    S.res = null;
    S.bell = '';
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
      S.form = {
        ...seed().form,
        how: x.direct ? 'direct' : 'dial',
        n: x.n,
        g: x.g,
        user: x.user === 'root' ? '' : x.user,
        note: x.note,
        addr: x.addr || '',
      };
    },
    edit: () => {
      const x = cur();
      clean();
      S.mode = 'edit';
      S.form = { ...seed().form, g: x.g, u: x.until, note: x.note, addr: x.addr || '', alert: x.alert || '' };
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
      ungrantAll(x);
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
      ungrantAll(x);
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
        S.done =
          x.s === 'off'
            ? '又连了一次，还是连不上'
            : x.refused
              ? '检查过了，仍然暂时拒绝登录'
              : x.s === 'mute'
                ? '检查过了，登录服务仍然没响应'
                : '检查过了，登录服务正常';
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
      S.acc = blank();
    },
    access: (a) => {
      clean();
      S.page = 'p';
      S.mode = 'access';
      S.sel2 = a;
      const p = person(a);
      S.acc = { role: p.role, groups: [...p.groups], machines: [...p.machines] };
    },
    takeaway: () => {
      const p = person(S.me),
        x = cur();
      change(() => {
        p.groups = p.groups.filter((g) => g !== x.g);
        p.machines = p.machines.filter((m) => m !== x.n);
      });
      S.open = true;
      S.done = '';
    },
    fill: (a) => {
      S.err = {};
      const f = S.form;
      f.n ||= 'cloud-3';
      f.addr = a === 'far' ? '192.0.2.250' : /250/.test(f.addr) || !f.addr ? 'cloud-3.example.com' : f.addr;
      f.key =
        a === 'priv'
          ? '-----BEGIN OPENSSH PRIVATE KEY-----\n（示例，不是真的私钥）\n-----END OPENSSH PRIVATE KEY-----'
          : `ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI${(a === 'other' ? 'Other' : 'Example').repeat(8).slice(0, 40)} root@${a === 'other' ? 'other' : 'cloud-3'}\necdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTY${'Example'.repeat(9)} root@${a === 'other' ? 'other' : 'cloud-3'}`;
    },
    bell: () => {
      S.busy = 'bell';
      S.bell = '';
      later(1200, () => {
        S.busy = '';
        S.bell = S.scene === 'bellbad' ? 'bad' : 'sent';
      });
    },
    nobell: () => {
      S.bell = '';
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
      if (S.mode === 'person') S.person.n ||= 'dave';
      S.person.k =
        a === 'pub'
          ? 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleExampleExampleExampleExampleExample dave@home'
          : '-----BEGIN OPENSSH PRIVATE KEY-----\n（示例，不是真的私钥）\n-----END OPENSSH PRIVATE KEY-----';
    },
    rm: (a) => {
      if (broken('rm')) return;
      const p = person(a),
        // 现在能登录的，加上以前登录过的：以前收回时忘了删公钥的，这里补上
        xs = enrolled().filter((x) => can(p, x) || p.past.includes(x.n)),
        old = xs.filter((x) => !can(p, x)).map((x) => x.n);
      let n = 0;
      for (const x of S.ms) {
        n += (x.logins || []).filter((l) => l[0] === a).length;
        if (x.logins) x.logins = x.logins.filter((l) => l[0] !== a);
      }
      S.ps = S.ps.filter((p) => p.n !== a);
      clean();
      S.res = {
        title: `已移除 ${esc(a)}`,
        say: [
          `${esc(a)} 不能再通过 hop 登录任何机器。${droppedText(n)}`,
          xs.length ? '' : `${esc(a)} 没有能登录的机器，以前也没登录过，机器上没有公钥要清理。`,
        ],
        del: { ps: [a], xs, also: old.length ? `下面的命令也包括以前登录过的 ${names(old)}。` : '' },
      };
      log('person_removed', '', 'alice', { p: a });
    },
    logout: () => {
      S = seed('login', S.me);
    },
    enter: () => {
      S = seed('daily', S.me);
    },
    reset: () => {
      S = seed(S.scene, S.me);
    },
  };
  const ADDR = /^([a-z0-9]([a-z0-9.-]*[a-z0-9])?|\[[0-9a-f:]+\])(:\d{1,5})?$/i;
  const BADADDR = '地址写成 cloud-3.example.com 或 192.0.2.31。端口不是 22 时写在后面，例如 192.0.2.31:2222';
  const cannotReach = (a) =>
    `hop 连不上 ${esc(a)}，等了 10 秒没有回应，没有保存。检查地址和端口，再看机器的防火墙有没有放行 hop。`;
  const checkNew = () => {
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
        old.s === 'inv' ? `${n} 已经有一条接入命令，要换一条就打开它重新生成` : `已经有一台叫 ${n} 的机器，换一个名字`;
    if (f.u && f.u < '2026-12-22') S.err.u = '到期日不能早于今天';
    if (/\s/.test(f.g.trim())) S.err.g = '分组名里不能有空格和看不见的字符';
    return n;
  };
  const laterText = (p, gs) =>
    p.role === 'admin'
      ? '以后接入的机器会自动装上，不用再执行。'
      : gs.length
        ? `以后接入到 ${esc(gs.join('、'))} 的机器会自动装上，不用再执行。`
        : '';
  const submit = {
    add: () => {
      const f = S.form,
        n = checkNew(),
        a = f.addr.trim();
      if (!a) S.err.addr = '请填 hop 要连接的地址';
      else if (!ADDR.test(a)) S.err.addr = BADADDR;
      if (/PRIVATE KEY/.test(f.key)) {
        S.err.key = '这是私钥，已经清掉，没有发给 hop。这里要的是主机公钥，用上面的命令取。';
        f.key = '';
      } else if (!f.key.trim()) S.err.key = '请粘贴主机公钥。没有它，hop 不能确认连到的是不是这台机器';
      else if (!/^(\S+\s+)?(ssh-(ed25519|rsa)|ecdsa-sha2-\S+)\s+[A-Za-z0-9+/=]{40,}/m.test(f.key))
        S.err.key = '这里面没有主机公钥。一把公钥是一整行，以 ssh-ed25519、ecdsa-sha2 或 ssh-rsa 开头';
      if (Object.keys(S.err).length || broken('all')) return;
      S.busy = 'add';
      later(1400, () => {
        S.busy = '';
        if (/250/.test(a)) S.err.addr = cannotReach(a);
        else if (/Other/.test(f.key))
          S.err.key = `${esc(a)} 给出的主机公钥和粘贴的不一样，没有加入。先确认地址没写错、公钥是从这台机器取来的；都没错，就可能是有人在中间冒充它。`;
        if (S.err.addr || S.err.key) return;
        S.ms = S.ms.filter((x) => x.n !== n);
        const x = {
          n,
          g: f.g.trim(),
          s: 'up',
          direct: true,
          addr: a,
          since: NOW,
          from: NOW - 0.05,
          on: [[NOW - 0.05, NOW]],
          bad: [],
          logins: [],
          note: f.note.trim(),
          user: f.user.trim() || 'root',
          until: f.u,
          at: '2026-12-22',
          check: 0,
        };
        S.ms.push(x);
        select(n);
        S.pick = 'use';
        S.q = '';
        log('added', n, 'alice', { a });
        log('online', n, '', { direct: true });
        S.res = {
          title: `已加入 ${n}`,
          say: [`hop 连上了它，主机公钥一致。现在能以 ${esc(x.user)} 登录的：${whoText(x)}。`],
          add: { of: '--machine ' + n, xs: [x], ps: S.ps.filter((p) => can(p, x)).map((p) => p.n) },
        };
      });
    },
    invite: () => {
      const f = S.form,
        n = checkNew();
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
        f = S.form,
        a = f.addr.trim();
      S.err = {};
      if (f.u && f.u < '2026-12-22') S.err.u = '到期日不能早于今天';
      if (/\s/.test(f.g.trim())) S.err.g = '分组名里不能有空格和看不见的字符';
      if (x.direct && !ADDR.test(a)) S.err.addr = BADADDR;
      if (S.err.u || S.err.g || S.err.addr || broken('all')) return;
      const save = () => {
        const g = f.g.trim(),
          t = [
            [g !== x.g, g ? `分组改为“${g}”` : '去掉了分组'],
            [f.u !== x.until, f.u ? `到期改为 ${f.u}` : '到期改为一直有效'],
            [f.note.trim() !== x.note, f.note.trim() ? `备注改为“${f.note.trim()}”` : '去掉了备注'],
            [a !== (x.addr || ''), `地址改为 ${a}`],
            [
              f.alert !== (x.alert || ''),
              f.alert === 'never' ? '改为断开后不通知' : `改为断开 ${ALERTS[f.alert]}后通知`,
            ],
          ]
            .filter((c) => c[0])
            .map((c) => c[1])
            .join('，');
        if (f.u !== x.until) x.soon = '';
        const c = change(() =>
          Object.assign(x, { g, until: f.u, note: f.note.trim(), alert: f.alert, addr: a || undefined }),
        );
        clean();
        const get = c.gained.map((e) => e[0]),
          lose = c.lost.map((e) => e[0]);
        if (get.length || lose.length)
          S.res = {
            title: '已保存',
            say: [
              get.length ? `${esc(get.join('、'))} 现在也能以 ${esc(x.user)} 登录这台机器。` : '',
              lose.length ? `${esc(lose.join('、'))} 不能再登录这台机器。${droppedText(c.dropped)}` : '',
              `现在能登录的：${whoText(x)}。`,
            ],
            add: get.length ? { of: '--machine ' + x.n, xs: [x], ps: get } : null,
            del: lose.length ? { ps: lose, xs: [x] } : null,
          };
        else S.done = t ? '已保存' : '没有改动';
        if (t) log('updated', x.n, 'alice', { t });
      };
      if (!x.direct || a === x.addr) return save();
      S.busy = 'add';
      later(1400, () => {
        S.busy = '';
        if (/250/.test(a)) S.err.addr = cannotReach(a);
        else save();
      });
    },
    // 一次保存，多了少了一起算：不会出现先收回再开放、中间断开登录的情况
    access: () => {
      if (broken('all')) return;
      const p = person(S.sel2),
        d = planned(p),
        n = esc(p.n);
      if (!d.role && !d.addG.length && !d.addM.length && !d.delG.length && !d.delM.length) {
        clean();
        S.res = { title: `${n} 的权限没有改动`, say: [nowCan(p)] };
        return;
      }
      const c = change(() => Object.assign(p, { role: d.q.role, groups: d.q.groups, machines: d.q.machines }));
      if (d.role) log('role_changed', '', 'alice', { p: p.n, role: p.role });
      d.addG.forEach((g) => log('granted', '', 'alice', { p: p.n, g }));
      d.addM.forEach((m) => log('granted', m, 'alice', { p: p.n }));
      d.delG.forEach((g) => log('ungranted', '', 'alice', { p: p.n, g }));
      d.delM.forEach((m) => log('ungranted', m, 'alice', { p: p.n }));
      const lost = c.lost.map((e) => e[1]),
        of = (ns) => enrolled().filter((x) => ns.includes(x.n)),
        // 这次开放涉及的都列上，不去猜哪些已经装过
        add =
          p.role === 'admin' && d.role
            ? enrolled()
            : reach(p).filter((x) => d.addG.includes(x.g) || d.addM.includes(x.n));
      clean();
      S.res = {
        title: `已保存 ${n} 的权限`,
        say: [nowCan(p), lost.length ? `${n} 不能再登录 ${names(lost)}。${droppedText(c.dropped)}` : ''],
        add: { of: p.n, ps: [p.n], xs: add },
        later: laterText(p, d.addG),
        del: { ps: [p.n], xs: of(lost), why: ` ${names(lost)} ` },
      };
    },
    person: () => {
      const isNew = S.mode === 'person',
        p = S.person,
        n = p.n.trim(),
        k = p.k.trim();
      S.err = {};
      if (isNew) {
        if (!n) S.err.n = '请填名字';
        else if (!/^[\p{L}\p{N}][\p{L}\p{N}_.-]{0,30}$/u.test(n))
          S.err.n = '人名只能用字母、数字和 - _ .，以字母或数字开头，最长 31 个字符，不能有空格';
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
      const d = planned(newcomer());
      if (isNew) S.ps.push({ ...d.q, n, at: '2026-12-22', keys: [key], past: [] });
      else person(n).keys.push(key);
      const x = person(n);
      clean();
      S.res = {
        title: isNew ? `已加入${ROLE[x.role]} ${esc(n)}` : `已给 ${esc(n)} 加上这把公钥`,
        say: isNew
          ? [nowCan(x), `把 <code>https://${HOST}</code> 发给 ${esc(n)}，页面上有第一次使用的配置方法。`]
          : [reach(x).length ? '' : `${esc(n)} 现在什么都登录不了，开放机器之后这把公钥才用得上。`],
        add: { of: n, ps: [n], xs: reach(x) },
        later: isNew
          ? laterText(x, x.groups)
          : reach(x).length
            ? `以后接入的、${esc(n)} 能登录的机器会自动装上，不用再执行。`
            : '',
      };
      log(isNew ? 'person_added' : 'person_key_added', '', 'alice', { p: n, role: isNew ? x.role : undefined });
      if (isNew) {
        x.groups.forEach((g) => log('granted', '', 'alice', { p: n, g }));
        x.machines.forEach((m) => log('granted', m, 'alice', { p: n }));
      }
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
      if ($('#line')) $('#line').innerHTML = line(S.form);
      if ($('#eff') && (d.form === 'g' || d.form === 'n')) $('#eff').innerHTML = effect();
      if ($('#fetch')) $('#fetch').innerHTML = run(MINE, fetchKeys(S.form));
    } else if (d.person) {
      S.person[d.person] = t.value;
      if ($('#sum')) $('#sum').innerHTML = summary(newcomer());
    } else if (d.how || d.role || d.grp || d.one) {
      const put = (a, v) => (t.checked ? [...a, v] : a.filter((x) => x !== v));
      if (d.how) S.form.how = d.how;
      if (d.role) S.acc.role = d.role;
      if (d.grp) S.acc.groups = put(S.acc.groups, d.grp);
      if (d.one) S.acc.machines = put(S.acc.machines, d.one);
      S.err = {};
      draw();
      const [k, v] = Object.entries(d)[0];
      $(`[data-${k}="${CSS.escape(v)}"]`)?.focus();
    } else if (t.id === 'code') S.typed = t.value;
    else if (t.id === 'q') {
      S.q = t.value;
      $('#rows').innerHTML = rows();
    } else if (d.filter) {
      S.f[d.filter] = t.value;
      draw();
    } else if (t.id === 'd-me') {
      // 换个人看，已经改过的数据留着：先用 alice 开放，再换成被开放的人看
      clean();
      Object.assign(S, { me: t.value, page: 'm', open: false, q: '', pick: 'use' });
      S.sel = mine()[0]?.n || '';
      draw();
    } else if (t.id === 'd-scene') {
      S = seed(t.value, S.me);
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

  // 地址后面可以带要看的情况，例如 console-phase3.html#empty，或 #m=vendor-a&phone&dark、#me=王工
  $('#d-scene').innerHTML = Object.entries(SCENES)
    .map(([k, t]) => `<option value="${k}">${t}</option>`)
    .join('');
  $('#d-me').innerHTML = Object.entries(VIEWERS)
    .map(([k, t]) => `<option value="${k}">${t}</option>`)
    .join('');
  const open = () => {
    const h = new URLSearchParams(location.hash.slice(1)),
      scene = Object.keys(SCENES).find((k) => h.has(k)) || 'daily';
    S = seed(scene, h.get('me') || 'alice');
    if (!admin()) S.sel = mine()[0]?.n || '';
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
