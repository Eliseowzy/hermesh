// Called in the isolated world. Never return the value of an editable field.
function actionTarget(mode) {
  let el = this;
  if (el === window) {
    el = document.activeElement;
    while (el?.shadowRoot?.activeElement) el = el.shadowRoot.activeElement;
  }
  if (el?.nodeType === Node.TEXT_NODE) el = el.parentElement;
  if (!el || el.matches('iframe,frame')) return {blocked: true};
  if (mode === 'selection') {
    const popup = el.closest('[role=combobox][aria-expanded=true]');
    const box = el.closest('[role=listbox],select') || popup?.querySelector('[role=listbox]');
    if (!box) return {};
    const item = ':is(a,button,div,li).item[data-value]';
    const openDropdown = !!popup && popup.contains(box) && box.checkVisibility() && !!box.querySelector(item);
    if (!box.contains(el) && !openDropdown) return {};
    const text = node => node?.textContent.trim().slice(0, 100);
    // Match the snapshot fallback only inside a listbox. A highlight can just be focus.
    let selector = '[aria-selected=true],[aria-checked=true],option:checked';
    if (box.matches('[role=listbox]')) selector += ',' + item + '.checked:not([aria-selected],[aria-checked])';
    const selected = [...box.querySelectorAll(selector)].slice(0, 5).map(text);
    const active = document.getElementById(box.getAttribute('aria-activedescendant'));
    const hint = document.getElementById(box.getAttribute('aria-describedby'));
    const focus = text(active) || (el !== box && box.contains(el) && text(el)) || 'list';
    return {openDropdown, selection: {focus, selected, hint: text(hint)}};
  }
  if (mode !== 'click') {
    const kind = (__inspect__).call(el, true).kind;
    if (kind === 'password' || kind === 'one_time_code') return {secret: true};
    if (mode === 'input') return {};
  }
  let button = el.closest('button, input[type=submit], input[type=image], input[type=button], a, [role=button], [role=link], [role=menuitem]');
  if (!button && mode === 'enter' && el.matches('input') && el.form) {
    button = [...el.form.elements].find(node => node.type === 'submit') || el.form;
  }
  if (!button && mode === 'click') button = el;
  if (!button) return {};
  const submit = button.type === 'submit' || button.type === 'image';
  const form = submit ? button.form : button.tagName === 'FORM' ? button : null;
  const path = (button.getAttribute('formaction') || form?.getAttribute('action') ||
    button.getAttribute('href') || '').split(/[?#]/)[0];
  const label = [button.getAttribute('aria-label'), button.getAttribute('title'),
    button.tagName === 'INPUT' && (submit || button.type === 'button') ? button.value : '',
    !button.isContentEditable && !button.matches('form,input,textarea,body,html') ? button.innerText : '',
    ...((button.getAttribute('aria-labelledby') || '').split(/\s+/).filter(Boolean).map(id => document.getElementById(id)?.textContent))
  ].filter(Boolean).join(' ').replace(/\s+/g, ' ').trim();
  // A navigation title can describe a checkout control. Keep checking its
  // destination and any other action words, and never relax button labels.
  const navigation = button.matches('a[href]:not([role],[onclick],[download],[aria-label],[aria-labelledby],[title])') &&
    button.origin === location.origin && button.pathname !== location.pathname;
  const action = navigation ? label.replace(/^check ?out (?=(?:button|link) \S)/i, '') : label;
  const signals = (action + ' ' + path).normalize('NFKC').replace(/[-_]/g, ' ');
  const match = /\b(check ?out|(?:place|submit|confirm) (?:the |your )?order|pay(?: now)?|confirm payment|buy now|delete|publish)\b|结[账帐算]|下单|提交订单|确认订单|付款|支付|立即购买|删除|发布/i.exec(signals);
  if (!match) return {};
  // Stable within this document, including keyboard activation without an element ref.
  const ids = globalThis.__herActionIds ??= new WeakMap();
  if (!ids.has(button)) ids.set(button, globalThis.__herActionId = (globalThis.__herActionId || 0) + 1);
  return {risk: match[0], label: label.slice(0, 120), id: ids.get(button)};
}
