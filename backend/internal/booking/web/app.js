'use strict';
// Luật thuần của trang đặt lịch, tách khỏi DOM để test được trong Node. Nội dung
// do khách hoặc studio nhập chỉ được đưa vào trang bằng textContent (CSP bật
// Trusted Types nên gán chuỗi HTML thô sẽ ném lỗi ngay).

(() => {
  const $ = (id) => document.getElementById(id);
  const T = (key, params) => bookingI18n.t(key, params);
  const base = location.pathname;
  const token = base.split('/').filter(Boolean).pop() || '';
  const state = {
    info: null, packageId: '', key: '', busy: false,
    slotsMode: false, slots: [], slotsLoading: false, slotStart: '', slotsError: '',
  };

  class ApiError extends Error {
    constructor(status, code, message, retryAfter) {
      super(message);
      this.status = status;
      this.code = code;
      this.retryAfter = retryAfter || 0;
    }
  }

  async function api(path, options = {}) {
    let res;
    try {
      res = await fetch(base + path, {
        method: options.method || 'GET',
        headers: options.body ? { 'Content-Type': 'application/json' } : {},
        body: options.body ? JSON.stringify(options.body) : undefined,
        credentials: 'same-origin',
        cache: 'no-store',
      });
    } catch {
      throw new ApiError(0, 'network', T('network'));
    }
    if (res.status === 204) return null;
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      throw new ApiError(res.status, data.code || '', data.message || '', Number(res.headers.get('Retry-After')) || 0);
    }
    return data;
  }

  function errorText(err) {
    if (!err) return T('err.generic');
    if (err.code === 'network') return T('network');
    if (err.status === 404 || err.code === 'not_found') return T('err.notFound');
    if (err.code === 'rate_limited' || err.status === 429) return T('err.rateLimited');
    if (err.code === 'forbidden' || err.status === 403) return T('err.forbidden');
    if (err.code === 'slot_full') return T('err.slotFull');
    if (err.code === 'slot_unavailable') return T('err.slotUnavailable');
    if (err.code === 'booking_state' || err.status === 409) return T('err.state');
    if (err.code === 'invalid_input' || err.status === 400) return T('err.invalidInput');
    return T('err.generic');
  }

  function setText(id, text) {
    const node = $(id);
    if (node) node.textContent = text || '';
  }

  function savedCode() {
    try { return localStorage.getItem('bookingCode:' + token) || ''; } catch { return ''; }
  }

  function saveCode(code) {
    try { if (code) localStorage.setItem('bookingCode:' + token, code); } catch { /* trình duyệt chặn lưu: bỏ qua */ }
  }

  function clearCode() {
    try { localStorage.removeItem('bookingCode:' + token); } catch { /* bỏ qua */ }
  }

  function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  }

  function renderPackages() {
    const box = $('packages');
    box.replaceChildren();
    const pkgs = (state.info && state.info.packages) || [];
    $('packages-empty').hidden = pkgs.length > 0;
    $('submit').disabled = pkgs.length === 0;
    for (const pkg of pkgs) {
      const label = el('label', 'pkg');
      const radio = document.createElement('input');
      radio.type = 'radio';
      radio.name = 'package';
      radio.value = pkg.id;
      radio.checked = !state.packageId || state.packageId === pkg.id;
      radio.addEventListener('change', () => {
        state.packageId = pkg.id;
        state.slotStart = '';
        if (state.slotsMode) void loadSlots();
      });
      if (!state.packageId) state.packageId = pkg.id;
      const body = el('span', 'pkg-body');
      const head = el('span', 'pkg-head');
      head.appendChild(el('strong', '', pkg.name));
      head.appendChild(el('span', 'pkg-price', T('pkgPrice', { p0: bookingRules.formatVnd(pkg.price) })));
      body.appendChild(head);
      if (pkg.description) body.appendChild(el('span', 'pkg-desc', pkg.description));
      body.appendChild(el('span', 'pkg-meta', T('pkgMeta', {
        p0: pkg.durationMinutes, p1: bookingRules.formatVnd(pkg.deposit),
      })));
      label.appendChild(radio);
      label.appendChild(body);
      box.appendChild(label);
    }
    if (state.info && state.info.message) {
      setText('studio-message', state.info.message);
      $('studio-message').hidden = false;
    }
  }

  function renderSlots() {
    const box = $('slots');
    box.replaceChildren();
    const slots = state.slots || [];
    $('slots-empty').hidden = slots.length > 0;
    if (slots.length === 0) {
      if (state.slotsLoading) setText('slots-empty', T('loading'));
      else if (state.slotsError) setText('slots-empty', state.slotsError);
      else setText('slots-empty', T('slotsEmpty', { p0: (state.info && state.info.slots && state.info.slots.daysAhead) || 0 }));
    }
    for (const day of bookingRules.groupSlots(slots)) {
      const group = el('div', 'slot-day');
      const wd = day.weekday >= 1 && day.weekday <= 7 ? T('weekday' + day.weekday) : '';
      group.appendChild(el('p', 'slot-day-title', wd ? wd + ' · ' + day.date : day.date));
      const times = el('div', 'slot-times');
      for (const slot of day.items) {
        const label = el('label', 'slot-opt');
        const radio = document.createElement('input');
        radio.type = 'radio';
        radio.name = 'slot';
        radio.value = String(slot.start || '');
        radio.checked = state.slotStart === slot.start;
        radio.addEventListener('change', () => { state.slotStart = String(slot.start || ''); });
        label.appendChild(radio);
        label.appendChild(el('span', '', String(slot.startTime || '') + '–' + String(slot.endTime || '')));
        times.appendChild(label);
      }
      group.appendChild(times);
      box.appendChild(group);
    }
  }

  async function loadSlots() {
    if (!state.slotsMode || !state.packageId) return;
    const packageId = state.packageId;
    if (state.slotsLoading) return; // lượt đang chạy sẽ tự tải lại nếu gói đổi
    state.slotsLoading = true;
    state.slotsError = '';
    $('slots-retry').hidden = true;
    renderSlots();
    try {
      const data = await api('/slots?packageId=' + encodeURIComponent(packageId));
      if (state.packageId !== packageId) return;
      state.slots = Array.isArray(data.slots) ? data.slots : [];
      state.slotsError = '';
      if (!state.slots.some(sl => sl.start === state.slotStart)) state.slotStart = '';
    } catch (err) {
      if (state.packageId !== packageId) return;
      state.slots = [];
      state.slotStart = '';
      state.slotsError = errorText(err) || T('slotsLoadFailed');
      $('slots-retry').hidden = false;
    } finally {
      state.slotsLoading = false;
      if (state.packageId !== packageId && state.slotsMode) void loadSlots();
      else renderSlots();
    }
  }

  function renderResult(data, options) {
    const req = data.request || {};
    setText('result-code', req.code || '');
    setText('result-status', `${T('statusLabel')}: ${T(bookingRules.statusKey(req.status))}`);
    const when = req.desiredTime ? `${req.desiredDate} ${req.desiredTime}` : `${req.desiredDate}`;
    if (req.slotTimezone) {
      setText('result-summary', T('summarySlot', {
        p0: req.packageName || '', p1: req.desiredDate || '', p2: req.desiredTime || '', p3: req.slotTimezone,
      }));
    } else {
      setText('result-summary', T('summary', { p0: req.packageName || '', p1: when }));
    }
    let holdText = '';
    if (req.holdState === 'held') {
      holdText = T('holdHeld', { p0: req.holdExpiresLocal || req.holdExpiresAt || '', p1: req.slotTimezone || '' });
    } else if (req.holdState === 'expired') holdText = T('holdExpired');
    else if (req.holdState === 'confirmed') holdText = T('holdConfirmed');
    else if (req.holdState === 'released') holdText = T('holdReleased');
    setText('result-hold', holdText);
    $('result-hold').hidden = !holdText;
    setText('result-price', `${T('pkgPrice', { p0: bookingRules.formatVnd(req.price) })} · ${T('pkgMeta', {
      p0: req.durationMinutes || 0, p1: bookingRules.formatVnd(req.deposit),
    })}`);
    const paid = $('result-paid');
    paid.textContent = req.depositPaid ? T('paidYes') : T('paidNo');
    paid.hidden = !(req.deposit > 0);
    const paymentBox = $('payment');
    const payment = data.payment;
    const canvas = $('qr');
    const lines = $('pay-lines');
    lines.replaceChildren();
    let drew = false;
    if (payment && payment.qr) {
      const ctx = canvas.getContext('2d');
      drew = ctx ? bookingRules.drawQr(ctx, payment.qr, 4) : false;
    }
    if (payment && drew) {
      for (const line of bookingRules.paymentLines(payment)) {
        const dt = el('dt', '', T(line.key));
        const dd = el('dd', '', line.value);
        lines.appendChild(dt);
        lines.appendChild(dd);
      }
      setText('pay-message', payment.message || '');
      $('pay-message').hidden = !payment.message;
      paymentBox.hidden = false;
    } else {
      paymentBox.hidden = true;
    }
    $('result-title').textContent = T('resultTitle');
    $('result').hidden = false;
    $('book-form').hidden = true;
    $('lookup').hidden = !options || !options.keepLookup;
    setText('saved-hint', T('savedHint'));
    $('saved-hint').hidden = !(options && options.saved);
    window.scrollTo(0, 0);
  }

  function showForm() {
    $('result').hidden = true;
    $('book-form').hidden = false;
    $('lookup').hidden = false;
    $('form-error').textContent = '';
    setText('saved-hint', '');
    $('saved-hint').hidden = true;
    state.key = bookingRules.newKey(typeof crypto !== 'undefined' ? crypto : null);
  }

  function formValues() {
    return {
      packageId: state.packageId,
      name: $('name').value,
      phone: $('phone').value,
      email: $('email').value,
      note: $('note').value,
      date: $('desired-date').value,
      time: $('desired-time').value,
      slotStart: state.slotStart,
    };
  }

  async function submitForm(event) {
    event.preventDefault();
    if (state.busy) return;
    const values = formValues();
    const check = bookingRules.validateForm(values, state.slotsMode);
    if (!check.ok) {
      $('form-error').textContent = T(check.errorKey);
      return;
    }
    if (!state.key) state.key = bookingRules.newKey(typeof crypto !== 'undefined' ? crypto : null);
    state.busy = true;
    $('submit').disabled = true;
    $('form-error').textContent = '';
    try {
      const data = await api('/requests', { method: 'POST', body: bookingRules.payload(values, state.key) });
      const code = (data.request && data.request.code) || '';
      if (code) saveCode(code);
      renderResult(data, { saved: !!code, keepLookup: true });
      state.key = '';
    } catch (err) {
      $('form-error').textContent = errorText(err);
    } finally {
      state.busy = false;
      $('submit').disabled = !(state.info && state.info.packages && state.info.packages.length);
    }
  }

  async function lookupCode(code, quiet) {
    const normalized = bookingRules.normalizeCode(code);
    if (!normalized) {
      if (!quiet) setText('lookup-error', T('err.notFound'));
      return;
    }
    if (!quiet) $('lookup-error').textContent = '';
    try {
      const data = await api('/requests/' + encodeURIComponent(normalized));
      if (data.request && data.request.code) saveCode(data.request.code);
      renderResult(data, { saved: true, keepLookup: true });
    } catch (err) {
      if (err.status === 404 || err.code === 'not_found') {
        if (quiet) clearCode();
        else $('lookup-error').textContent = T('err.notFound');
        return;
      }
      if (!quiet) $('lookup-error').textContent = errorText(err);
    }
  }

  function bind() {
    $('book-form').addEventListener('submit', submitForm);
    $('lookup-btn').addEventListener('click', () => void lookupCode($('lookup-code').value, false));
    $('lookup-code').addEventListener('keydown', (e) => {
      if (e.key === 'Enter') { e.preventDefault(); void lookupCode($('lookup-code').value, false); }
    });
    $('new-btn').addEventListener('click', () => {
      state.packageId = ''; state.slotStart = ''; state.slots = []; renderPackages(); showForm();
      if (state.slotsMode) void loadSlots();
    });
    $('slots-retry').addEventListener('click', () => void loadSlots());
  }

  async function start() {
    bind();
    $('desired-date').min = bookingRules.today(new Date());
    showForm();
    try {
      const info = await api('/info');
      state.info = info;
      if (info && info.title) setText('studio-title', info.title);
      state.slotsMode = !!(info && info.slots && info.slots.enabled);
      if (state.slotsMode) {
        $('flex-time').hidden = true;
        $('slots-box').hidden = false;
        $('desired-date').required = false;
        setText('slots-tz', T('slotsTz', { p0: info.slots.timezone || '' }));
      }
      renderPackages();
      if (state.slotsMode) await loadSlots();
      $('content').hidden = false;
      $('loading').hidden = true;
      const saved = savedCode();
      if (saved) {
        $('lookup-code').value = saved;
        await lookupCode(saved, true);
      }
    } catch (err) {
      $('loading').hidden = true;
      if (err.status === 404 || err.code === 'not_found') {
        $('notfound').hidden = false;
      } else {
        $('load-error-wrap').hidden = false;
        $('load-error').textContent = T('loadFailed');
        $('retry').hidden = false;
      }
    }
  }

  $('retry').addEventListener('click', () => location.reload());
  void start();
})();
