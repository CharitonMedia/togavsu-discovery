/* Firm review page helpers (slice E). The page works without this file: every form
   posts and comes back to the same request. This adds keyboard steps (j next, k
   previous, c come back), saves notes and the objection when the box loses focus, saves
   forms without a reload, and saves what is still unsaved before the page goes. */
(function () {
  'use strict';

  function start() {
    var root = document.querySelector('[data-review]');
    if (!root) {
      return;
    }
    document.documentElement.classList.add('review-js');
    var keys = root.querySelector('[data-review-keys]');
    if (keys) {
      keys.hidden = false;
    }
    var list = root.querySelector('[data-review-list]');
    if (list && window.matchMedia && window.matchMedia('(max-width: 1199px)').matches) {
      list.open = false;
    }
    var current = root.querySelector('.review-item.is-current a');
    if (current && current.scrollIntoView && list && list.open) {
      current.scrollIntoView({ block: 'nearest' });
    }

    var forms = root.querySelectorAll('form[data-review-save]');
    for (var i = 0; i < forms.length; i++) {
      setupForm(forms[i]);
    }
    var copy = root.querySelector('[data-copy-client]');
    var firm = root.querySelector('[data-firm-text]');
    var answer = root.querySelector('[data-client-answer]');
    if (copy && firm && answer) {
      copy.hidden = false;
      copy.addEventListener('click', function () {
        firm.value = answer.textContent;
        firm.focus();
      });
    }

    document.addEventListener('keydown', function (ev) {
      if (ev.defaultPrevented || ev.altKey || ev.ctrlKey || ev.metaKey || typing(ev.target)) {
        return;
      }
      var key = ev.key;
      if (key === 'j') {
        step(root.querySelector('[data-review-next]'));
      } else if (key === 'k') {
        step(root.querySelector('[data-review-prev]'));
      } else if (key === 'c') {
        var cb = root.querySelector('[data-comeback-button]');
        if (cb) {
          cb.click();
        }
      } else {
        return;
      }
      ev.preventDefault();
    });

    // Keep what the person typed if they leave by a link, the back button or closing.
    window.addEventListener('pagehide', function () {
      for (var i = 0; i < forms.length; i++) {
        if (dirty(forms[i]) && navigator.sendBeacon) {
          navigator.sendBeacon(forms[i].action, body(forms[i], null));
          markSaved(forms[i]);
        }
      }
    });

    function step(link) {
      if (!link) {
        return;
      }
      saveDirty().then(function () {
        window.location.href = link.href;
      });
    }

    function saveDirty() {
      var waits = [];
      for (var i = 0; i < forms.length; i++) {
        if (dirty(forms[i])) {
          waits.push(save(forms[i], null));
        }
      }
      return Promise.all(waits);
    }
  }

  function typing(el) {
    if (!el) {
      return false;
    }
    var tag = el.tagName;
    return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || el.isContentEditable;
  }

  // The text fields a form saves, with the value last saved.
  function fields(form) {
    return form.querySelectorAll('textarea');
  }

  function markSaved(form) {
    var fs = fields(form);
    for (var i = 0; i < fs.length; i++) {
      fs[i].setAttribute('data-saved-value', fs[i].value);
    }
  }

  function dirty(form) {
    var fs = fields(form);
    for (var i = 0; i < fs.length; i++) {
      if (fs[i].value !== fs[i].getAttribute('data-saved-value')) {
        return true;
      }
    }
    return false;
  }

  // The form's fields without _return, so the endpoint answers with JSON.
  function body(form, submitter) {
    var data = new URLSearchParams();
    var els = form.elements;
    for (var i = 0; i < els.length; i++) {
      var el = els[i];
      if (!el.name || el.name === '_return' || el.disabled) {
        continue;
      }
      if (el.type === 'submit' || el.tagName === 'BUTTON') {
        if (el === submitter) {
          data.append(el.name, el.value);
        }
        continue;
      }
      data.append(el.name, el.value);
    }
    return data;
  }

  function say(form, text, isError) {
    var out = form.querySelector('[data-review-saved]');
    if (!out) {
      return;
    }
    out.textContent = text;
    out.classList.toggle('is-error', !!isError);
  }

  function save(form, submitter) {
    say(form, 'Saving');
    return fetch(form.action, {
      method: 'POST',
      body: body(form, submitter),
      credentials: 'same-origin',
      keepalive: true,
      headers: { Accept: 'application/json' }
    }).then(function (res) {
      return res.json().catch(function () {
        return {};
      }).then(function (out) {
        if (!res.ok) {
          throw new Error(out && out.message ? out.message : 'not saved');
        }
        return out;
      });
    }).then(function (out) {
      markSaved(form);
      var now = new Date();
      var time = now.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
      say(form, 'Saved ' + time);
      return out;
    }).catch(function (err) {
      say(form, 'Not saved: ' + err.message + '. Use the button to try again.', true);
    });
  }

  function setupForm(form) {
    markSaved(form);
    var auto = form.querySelectorAll('[data-autosave]');
    for (var i = 0; i < auto.length; i++) {
      auto[i].addEventListener('blur', function () {
        if (dirty(form)) {
          save(form, null);
        }
      });
    }
    form.addEventListener('submit', function (ev) {
      var submitter = ev.submitter || null;
      ev.preventDefault();
      if (submitter && submitter.hasAttribute('data-objection-add')) {
        addObjection(form);
        return;
      }
      save(form, submitter).then(function (out) {
        if (out && form.hasAttribute('data-review-comeback')) {
          comeBack(form, out.come_back);
        }
      });
    });
  }

  // Adds the chosen library text to the end of the objection box, then saves the box.
  function addObjection(form) {
    var pick = form.querySelector('[data-objection-library]');
    var box = form.querySelector('[data-objection-text]');
    var opt = pick && pick.options[pick.selectedIndex];
    var text = opt ? opt.getAttribute('data-text') : '';
    if (!text || !box) {
      say(form, 'Choose an objection first.', true);
      if (pick) {
        pick.focus();
      }
      return;
    }
    var cur = box.value.replace(/\s+$/, '');
    if (cur.indexOf(text) === -1) {
      box.value = cur ? cur + '\n\n' + text : text;
    }
    save(form, null);
    box.focus();
  }

  function comeBack(form, on) {
    var value = form.querySelector('[data-comeback-value]');
    var state = form.querySelector('[data-comeback-state]');
    var button = form.querySelector('[data-comeback-button]');
    if (value) {
      value.value = on ? 'false' : 'true';
    }
    if (state) {
      state.textContent = on ? 'Marked to come back to.' : 'Not marked to come back to.';
    }
    if (button && button.firstChild) {
      button.firstChild.nodeValue = on ? 'Clear the come back mark ' : 'Mark to come back to this ';
    }
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', start);
  } else {
    start();
  }
})();
