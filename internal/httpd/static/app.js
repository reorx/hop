// The script of hop's web pages. hop renders the pages, this only moves what it
// has rendered: it asks for the current page again every few seconds and puts in
// place what has changed, and it sends the forms without leaving the page.
//
// What the templates tell it:
//   data-part="name"   a piece that is replaced on its own. Parts can be nested.
//   data-state         on a part: if this changes, all of the part is replaced,
//                      whatever somebody is doing in it.
//   data-hold          on a part: never replaced while it is open.
//   data-keep          on a part: only replaced together with the part around it.
//   data-asking        a question that is waiting for a yes.
//   data-soft          a link to the same page in another state.
//   data-preview       on a form: the fields that change what sending it would do.
//                      hop is asked for that while somebody fills it in, and
//                      answers with pieces of the page that have a data-effect.
//   data-group         a box for a whole group of machines, with those of each one.
//   data-go            a choice that leads to another form for the same thing.
//   data-connects      a button that makes hop connect to the address in the form.
//   data-test          a form that sends a test alert and leaves the page as it is.
//   data-viewer        on #app: who is looking and what they may do.
//   data-refused       on #app: "asked" if there is nothing else at this address for
//                      them, "sent" if that is the answer to a form.
//   data-copy, data-busy, data-tip, data-search, data-filter, data-dismiss
(() => {
  'use strict';
  const POLL_EVERY = 2500, // so that a change is on the page within 3 seconds
    NO_ANSWER = 5000,
    SUBMIT_LIMIT = 60000,
    WHILE_TYPING = 200,
    REMEMBER_FOR = 10 * 60 * 1000;
  const $ = (selector, from = document) => from.querySelector(selector);
  const $$ = (selector, from = document) => [...from.querySelectorAll(selector)];
  const here = () => location.pathname + location.search;
  const make = (tag, className, text) => Object.assign(document.createElement(tag), { className, textContent: text });

  // ---- Logging in ----

  // Where somebody wanted to go is kept until they have opened the link, which
  // is usually in another tab.
  const NEXT = 'hop-next';
  function rememberPlace() {
    try {
      localStorage.setItem(NEXT, JSON.stringify({ to: here(), at: Date.now() }));
    } catch {} // storage may be turned off; then the login leads to the machines
  }
  function rememberedPlace() {
    try {
      const { to, at } = JSON.parse(localStorage.getItem(NEXT));
      localStorage.removeItem(NEXT);
      if (Date.now() - at < REMEMBER_FOR && /^\/(?![/\\])/.test(to)) return to;
    } catch {}
    return '/';
  }

  function gate() {
    const page = $('.gate');
    if (!page) return;
    if (location.pathname !== '/login') return rememberPlace();
    const code = location.hash.slice(1);
    if (code) {
      history.replaceState(null, '', '/login'); // not into the history, nor into a screenshot
      logIn(code);
    } else if (page.dataset.in) {
      location.replace('/');
    }
  }

  function logIn(code) {
    $('.gate h1').textContent = '正在登录…';
    const form = Object.assign(document.createElement('form'), { method: 'post', action: '/login', hidden: true });
    for (const [name, value] of Object.entries({ code, next: rememberedPlace() })) {
      form.append(Object.assign(document.createElement('input'), { type: 'hidden', name, value }));
    }
    document.body.append(form);
    form.submit();
  }

  // ---- Putting a page in place ----

  let seen = new Map(); // what hop has sent for each part, by name
  let tag = ''; // of the page as it was sent last
  let turn = 0; // answers to an earlier turn come too late

  const parse = (html) => new DOMParser().parseFromString(html, 'text/html');
  const part = (name, from) => $(`[data-part="${name}"]`, from);
  const partsIn = (el) =>
    $$('[data-part]', el).filter((p) => p.parentElement.closest('[data-part]') === (el.dataset?.part ? el : null));

  function takeStock(from = document) {
    if (from.dataset?.part) seen.set(from.dataset.part, from.outerHTML);
    for (const p of $$('[data-part]', from)) seen.set(p.dataset.part, p.outerHTML);
  }

  // carryOver keeps what somebody has unfolded, and the focus on a button.
  function carryOver(old, fresh) {
    const before = $$('details', old),
      after = $$('details', fresh);
    if (before.length === after.length) before.forEach((d, i) => (after[i].open = d.open));
    const focused = old.contains(document.activeElement) && document.activeElement;
    return () => {
      if (!focused) return;
      const same = $$(focused.tagName, fresh).find((e) => e.textContent === focused.textContent);
      same?.focus({ preventScroll: true });
    };
  }

  function replace(old, fresh) {
    takeStock(fresh); // only of this part, those next to it may still be old
    const node = document.importNode(fresh, true),
      refocus = carryOver(old, node);
    old.replaceWith(node);
    refocus();
  }

  let pressed = false; // a click is lost if its button is replaced halfway
  for (const [event, value] of [
    ['pointerdown', true],
    ['pointerup', false],
    ['pointercancel', false],
  ]) {
    addEventListener(event, () => setTimeout(() => (pressed = value)), true);
  }

  function inUse(el) {
    const active = document.activeElement,
      selection = getSelection();
    return (
      pressed ||
      (el.contains(active) && active.matches('input,textarea,select')) ||
      $('[data-asking],.err', el) !== null || // an error stays until something is done about it
      $$('input:not([type=hidden]),textarea', el).some((i) => i.value !== i.defaultValue) ||
      (!selection.isCollapsed && selection.containsNode(el, true))
    );
  }

  // update brings the parts in el up to date with those in the page that came.
  // It returns whether some had to be left as they are, because they are in use.
  function update(el, page) {
    let left = false;
    for (const old of partsIn(el)) {
      const { part: name, state, hold, keep } = old.dataset,
        fresh = part(name, page);
      if (!fresh || hold !== undefined) continue;
      if (state !== fresh.dataset.state) replace(old, fresh);
      else if (keep !== undefined) continue;
      else if (partsIn(old).length) left = update(old, page) || left;
      else if (seen.get(name) === fresh.outerHTML) continue;
      else if (inUse(old)) left = true;
      else replace(old, fresh);
    }
    return left;
  }

  // show puts a whole page in place of the current one.
  function show(page) {
    const fresh = document.importNode($('#app', page), true),
      moved = fresh.dataset.address && new URL(fresh.dataset.address, location).pathname !== location.pathname;
    if (!moved) carryOver($('#app'), fresh);
    $('#app').replaceWith(fresh);
    document.title = page.title;
    if (fresh.dataset.address) history.replaceState(null, '', fresh.dataset.address);
    seen = new Map();
    tag = '';
    $('#tip').hidden = true;
    settle();
    if (moved) scrollTo(0, 0);
  }

  // settle does what every new page needs.
  function settle() {
    takeStock();
    const zone = $('.zone');
    if (zone) zone.hidden = -new Date().getTimezoneOffset() === Number($('#app').dataset.offset);
    $$('[data-group]').forEach(coverGroup);
    if (!$('[data-go]')) draft = {};
    gate();
  }

  // ---- Keeping it up to date ----

  let timer,
    failures = 0,
    submitting = false;
  const asked = {}; // the last request of each kind; a new one takes its place

  async function ask(limit, init, kind = 'page') {
    asked[kind]?.abort();
    const request = (asked[kind] = new AbortController()),
      wait = setTimeout(() => request.abort('no answer'), limit);
    try {
      const answer = await fetch(init.url, { cache: 'no-store', signal: request.signal, ...init });
      return {
        status: answer.status,
        html: await answer.text(),
        tag: answer.headers.get('ETag') || '',
        url: answer.url,
      };
    } catch {
      return { status: 0, silent: request.signal.reason === 'no answer' };
    } finally {
      clearTimeout(wait);
    }
  }

  function pollLater() {
    clearTimeout(timer);
    timer = setTimeout(poll, POLL_EVERY);
  }

  async function poll() {
    clearTimeout(timer);
    if (document.hidden || submitting) return;
    const waiting = $('.gate') !== null;
    if (waiting && location.pathname === '/login') return;
    const mine = ++turn,
      headers = { 'X-Hop-Poll': '1' };
    if (tag) headers['If-None-Match'] = tag;
    if ($('.side')?.dataset.machine) headers['X-Hop-Shown'] = $('.side').dataset.machine;
    const answer = await ask(NO_ANSWER, { url: here(), headers });
    if (mine !== turn) return;
    if (waiting) {
      if (answer.status === 200) location.reload(); // logged in from another tab
      return;
    }
    if ([200, 304, 401, 403, 404].includes(answer.status)) {
      failures = 0;
      regain();
      take(answer);
    } else if (++failures > 1 || answer.silent) {
      lose();
    }
    pollLater();
  }

  function take({ status, html, tag: newTag }) {
    if (status === 304) return;
    const page = parse(html),
      fresh = $('#app', page)?.dataset,
      { viewer, refused } = $('#app').dataset;
    if (!fresh) return;
    if (status === 401 || fresh.viewer !== viewer) return show(page);
    if (refused !== 'sent') {
      if (fresh.refused !== refused) return show(page);
      document.title = page.title;
    }
    tag = update(document, page) ? '' : newTag; // without a tag, hop sends all of it again
    $('#app').dataset.clock = fresh.clock;
  }

  const lost = () => $('.lost') !== null;

  function lose() {
    if (lost() || $('.gate')) return;
    const notice = make('p', 'lost', `连不上 hop，正在重试。下面是 ${$('#app').dataset.clock} 的情况，可能已经变了。`);
    notice.role = 'alert';
    $('.top').after(notice);
    $('#page').classList.add('stale');
    for (const e of $$('#page :is(button:not([data-copy]),input,select,textarea):enabled')) {
      e.disabled = true;
      e.dataset.off = '';
    }
    for (const link of $$('#page a.btn')) link.setAttribute('aria-disabled', 'true');
  }

  function regain() {
    if (!lost()) return;
    $('.lost').remove();
    $('#page').classList.remove('stale');
    for (const e of $$('[data-off]')) {
      e.disabled = false;
      delete e.dataset.off;
    }
    for (const link of $$('a[aria-disabled]')) link.removeAttribute('aria-disabled');
  }

  // ---- What people do ----

  // typedIn is what somebody has entered in the forms of el, but not sent yet.
  // Opening a question next to it must not lose it.
  const typedIn = (el) =>
    $$('form[method=post] :is(input:not([type=hidden]),textarea)', el || document)
      .filter((field) => field.value !== field.defaultValue)
      .map(({ form, name, value }) => ({ action: form.getAttribute('action'), name, value }));

  function typeAgain(typed) {
    for (const { action, name, value } of typed) {
      const form = $$('form').find((f) => f.getAttribute('action') === action);
      if (form?.elements[name]) form.elements[name].value = value;
    }
  }

  // draft is what has been entered for a new machine, in either of the two forms.
  let draft = {};

  async function otherForm(choice) {
    for (const { type, name, value } of choice.form.elements) if (name && type !== 'radio') draft[name] = value;
    await load(choice.dataset.go);
    const now = $('[data-go]:checked');
    if (now?.dataset.go !== choice.dataset.go) return;
    for (const [name, value] of Object.entries(draft)) if (now.form.elements[name]) now.form.elements[name].value = value;
    now.focus({ preventScroll: true });
    preview(now.form);
  }

  // load goes to another state of the page without losing the place on it.
  async function load(address) {
    clearTimeout(timer);
    const mine = ++turn,
      answer = await ask(NO_ANSWER, { url: address });
    if (mine !== turn) return;
    const page = answer.status && parse(answer.html);
    if (!page || !$('#app', page)) return location.assign(address);
    const typed = typedIn($('.side'));
    show(page);
    typeAgain(typed);
    const question = $('[data-asking]');
    question?.focus({ preventScroll: true });
    question?.scrollIntoView({ block: 'nearest' });
    pollLater();
  }

  const UNKNOWN = '连接断了，不知道有没有生效。等页面恢复后，看上面的状态再决定要不要重做。';

  async function submit(form, button) {
    if (submitting) return;
    submitting = true;
    clearTimeout(timer);
    const mine = ++turn,
      label = button?.textContent;
    const body = new URLSearchParams(new FormData(form, button));
    if (button) {
      button.disabled = true;
      button.textContent = busyLabel(form, button) || label;
    }
    const answer = await ask(SUBMIT_LIMIT, { url: form.action, method: 'POST', body });
    submitting = false;
    if (mine !== turn) return;
    const page = answer.status && parse(answer.html);
    if (page && $('#app', page)) {
      show(page);
      const wrong = $('[aria-invalid=true]');
      wrong?.focus({ preventScroll: true });
      (wrong || $('.done,.alert[role=alert],.err'))?.scrollIntoView({ block: 'nearest' });
      return pollLater();
    }
    if (button) {
      button.disabled = false;
      button.textContent = label;
    }
    const gone = !answer.status || answer.status > 500; // a proxy answers for a hop that is gone
    complain(form, gone ? UNKNOWN : answer.html.trim().slice(0, 200));
    if (form.dataset.preview) previewLater(form, 0);
    poll();
  }

  function busyLabel(form, button) {
    const { address, was_address: was } = form.elements;
    if (button.dataset.connects === undefined || !address?.value.trim() || address.value === was?.value)
      return button.dataset.busy;
    return `正在连接 ${address.value.trim().replace(/:\d+$/, '')}…`;
  }

  // complain says next to the buttons of a form what went wrong.
  function complain(form, message) {
    $('.err[data-net]', form)?.remove();
    const notice = make('p', 'err', message);
    notice.role = 'alert';
    notice.dataset.net = '';
    const buttons = $('.acts', form);
    buttons ? buttons.before(notice) : form.append(notice);
  }

  document.addEventListener('submit', (e) => {
    const form = e.target;
    if (form.dataset.search !== undefined || form.dataset.filter !== undefined) {
      e.preventDefault();
      return;
    }
    if (form.method !== 'post' || form.getAttribute('action') === '/login') return;
    e.preventDefault();
    if (lost()) return;
    form.dataset.test === undefined ? submit(form, e.submitter) : testAlert(form);
  });

  // ---- What a form would do ----

  let thinking,
    thought = 0;
  function previewLater(form, delay) {
    clearTimeout(thinking);
    thinking = setTimeout(preview, delay, form);
  }

  async function preview(form) {
    if (!form.isConnected || submitting) return;
    if (lost()) return previewLater(form, POLL_EVERY); // its fields cannot be used now
    const places = $$('[data-effect]', form),
      fields = new URLSearchParams(new FormData(form));
    for (const secret of ['key', 'host_key']) fields.delete(secret); // makes no difference here
    fields.set('preview', '1');
    for (const place of places) place.setAttribute('aria-busy', 'true');
    const mine = ++thought,
      answer = await ask(NO_ANSWER, { url: form.action, method: 'POST', body: fields }, 'effect');
    if (mine !== thought || submitting) return;
    if (answer.status === 401 || answer.status === 403) return poll();
    if (answer.status !== 200) return previewLater(form, POLL_EVERY);
    putEffects(places, parse(answer.html));
  }

  function putEffects(places, answer) {
    if (pressed) return void setTimeout(putEffects, 50, places, answer);
    for (const place of places) {
      const fresh = $(`[data-effect="${place.dataset.effect}"]`, answer);
      if (fresh && fresh.innerHTML !== place.innerHTML) {
        const focused = place.contains(document.activeElement) && document.activeElement.tagName;
        place.replaceChildren(...document.importNode(fresh, true).childNodes);
        if (focused) $(focused, place)?.focus({ preventScroll: true });
      }
      place.removeAttribute('aria-busy');
    }
  }

  // coverGroup shows that a group includes each of its machines. What was ticked for
  // them alone comes back when the group is not ticked any more.
  function coverGroup(group) {
    const [all, ...ones] = $$('input', group);
    for (const one of ones) {
      if (all.checked === one.disabled) continue;
      if (all.checked) one.dataset.alone = one.checked;
      one.checked = all.checked || one.dataset.alone === 'true';
      one.disabled = all.checked;
    }
  }

  // ---- Alerts ----

  function ring(text, dismiss) {
    const box = make('div', 'bell'),
      button = Object.assign(make('button', 'small', '知道了'), { type: 'button' });
    box.role = 'status';
    box.append(make('p', '', text));
    button.dataset.dismiss = '';
    if (dismiss) box.append(button);
    part('bell').replaceChildren(box);
  }

  async function testAlert(form) {
    if ($('.me')) $('.me').open = false;
    ring('正在发测试通知…');
    const answer = await ask(SUBMIT_LIMIT, { url: form.action, method: 'POST' }, 'test');
    if (answer.status === 401 || answer.status === 403) return poll();
    const page = answer.status && parse(answer.html),
      fresh = page && part('bell', page);
    if (!part('bell')) return;
    if (fresh) return replace(part('bell'), fresh);
    ring(answer.status ? page.title || answer.html.trim().slice(0, 200) : 'hop 没有回应，不知道测试通知发出没有。', true);
  }

  // ---- Clicks and keys ----

  document.addEventListener('click', (e) => {
    const copying = e.target.closest('[data-copy]');
    if (copying) return copy(copying);
    if (e.target.closest('[data-dismiss]')) return part('bell').replaceChildren();
    const menu = $('.me[open]');
    if (menu && !menu.contains(e.target)) menu.open = false;
    const link = e.target.closest('a[href]');
    if (!link || link.origin !== location.origin || !link.closest('#page')) return;
    if (lost()) return e.preventDefault(); // there is nothing to go to
    if (link.dataset.soft === undefined || e.ctrlKey || e.metaKey || e.shiftKey || e.button) return;
    e.preventDefault();
    load(link.getAttribute('href'));
  });
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return;
    const menu = $('.me[open]');
    if (!menu) return;
    menu.open = false;
    $('summary', menu).focus();
  });

  function copy(button) {
    const say = (text) => {
      const label = (button.dataset.label ||= button.textContent);
      button.textContent = text;
      setTimeout(() => (button.textContent = label), 1600);
    };
    const text = button.dataset.copy || $('code', button.parentElement).textContent;
    if (!navigator.clipboard) return say('请手动选中'); // without HTTPS
    navigator.clipboard.writeText(text).then(
      () => say('已复制'),
      () => say('请手动选中'),
    );
  }

  // Looking for machines filters the list with every letter.
  let typing;
  function search(form) {
    clearTimeout(typing);
    typing = setTimeout(() => {
      const query = new URLSearchParams(location.search),
        words = form.elements.q.value.trim();
      words ? query.set('q', words) : query.delete('q');
      history.replaceState(null, '', location.pathname + (query.size ? '?' + query : ''));
      poll();
    }, 150);
  }

  const PRIVATE_KEY = /PRIVATE KEY-----|PuTTY-User-Key-File/;

  function forgetPrivateKey(field) {
    field.value = '';
    field.setAttribute('aria-invalid', 'true');
    const around = field.closest('label') || field;
    if (around.nextElementSibling?.matches('.err')) around.nextElementSibling.remove();
    const notice = make(
      'p',
      'err',
      field.name === 'host_key'
        ? '这是私钥，已经清掉，没有发给 hop。这里要的是主机公钥，用上面的命令取。'
        : '这是私钥，已经清掉，没有发给 hop。私钥不要给任何人；这里要的是文件名以 .pub 结尾的那一份。',
    );
    notice.role = 'alert';
    around.after(notice);
  }

  document.addEventListener('input', (e) => {
    const field = e.target,
      form = field.form;
    if (!form) return;
    if (field.matches('input,textarea') && PRIVATE_KEY.test(field.value)) return forgetPrivateKey(field);
    if (field.dataset.go) return otherForm(field);
    const group = field.closest('[data-group]');
    if (group) coverGroup(group);
    if (!e.isComposing) entered(field);
  });
  document.addEventListener('compositionend', (e) => e.target.form && entered(e.target));

  function entered({ form, name, type }) {
    if (form.dataset.search !== undefined) search(form);
    if (form.dataset.preview?.split(' ').includes(name))
      previewLater(form, type === 'checkbox' || type === 'radio' ? 0 : WHILE_TYPING);
  }

  document.addEventListener('change', (e) => {
    const form = e.target.form;
    if (form?.dataset.filter === undefined) return;
    const query = new URLSearchParams([...new FormData(form)].filter(([, value]) => value));
    load(form.getAttribute('action') + (query.size ? '?' + query : ''));
  });

  // What a stretch of the timeline means, at the pointer.
  document.addEventListener('pointermove', (e) => {
    const stretch = e.target.closest?.('[data-tip]'),
      tip = $('#tip');
    tip.hidden = !stretch;
    if (!stretch) return;
    const [what, when] = stretch.dataset.tip.split('|');
    tip.replaceChildren(make('b', '', what), when);
    tip.style.left = Math.max(8, Math.min(e.clientX + 14, innerWidth - tip.offsetWidth - 8)) + 'px';
    tip.style.top = Math.min(e.clientY + 18, innerHeight - tip.offsetHeight - 8) + 'px';
  });

  document.addEventListener('visibilitychange', poll);
  addEventListener('pageshow', (e) => e.persisted && poll());
  addEventListener('hashchange', gate); // a new link was pasted over the used one
  settle();
  pollLater();
})();
