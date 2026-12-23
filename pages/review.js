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

    root.addEventListener('click', function (ev) {
      var link = ev.target.closest('[data-review-next], [data-review-prev], .review-item a');
      if (link && !ev.defaultPrevented && !ev.ctrlKey && !ev.metaKey && !ev.shiftKey && !ev.altKey) {
        ev.preventDefault();
        step(link);
      }
    });

    var stageSubmitting = false;
    document.addEventListener('submit', function (ev) {
      var form = ev.target;
      if (ev.defaultPrevented || !form.closest('.page-actions') ||
          !/\/(review-done|attorney-approve)$/.test(new URL(form.action).pathname)) {
        return;
      }
      ev.preventDefault();
      if (stageSubmitting) {
        return;
      }
      stageSubmitting = true;
      saveDirty().then(function (results) {
        if (results.every(Boolean)) {
          HTMLFormElement.prototype.submit.call(form);
        } else {
          stageSubmitting = false;
        }
      });
    });

    // Browsers can cancel foreground requests on navigation. Keep the current text
    // in this tab before attempting any network save.
    window.addEventListener('beforeunload', function (ev) {
      for (var i = 0; i < forms.length; i++) {
        if ((dirty(forms[i]) || forms[i].reviewSave) && !storeDraft(forms[i])) {
          ev.preventDefault();
          ev.returnValue = '';
          break;
        }
      }
    });
    window.addEventListener('pagehide', function () {
      for (var i = 0; i < forms.length; i++) {
        if (dirty(forms[i]) || forms[i].reviewSave) {
          storeDraft(forms[i]);
          saveCurrent(forms[i], true);
        }
      }
    });

    function step(link) {
      if (!link) {
        return;
      }
      saveDirty().then(function (results) {
        if (results.every(Boolean)) {
          window.location.href = link.href;
        }
      });
    }

    function saveDirty() {
      var waits = [];
      for (var i = 0; i < forms.length; i++) {
        waits.push(saveCurrent(forms[i]));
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

  function markSaved(form, submitted) {
    var fs = fields(form);
    for (var i = 0; i < fs.length; i++) {
      fs[i].setAttribute('data-saved-value', submitted ? submitted.get(fs[i].name) : fs[i].value);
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

  function draftKey(form) {
    var user = form.closest('[data-review]').getAttribute('data-review-user');
    var names = Array.from(fields(form), function (field) { return field.name; });
    return user && names.length ? JSON.stringify(['discovery-review', user, new URL(form.action).pathname, names]) : '';
  }

  function storeDraft(form) {
    var key = draftKey(form);
    if (!key) {
      return !dirty(form);
    }
    try {
      var values = Array.from(fields(form), function (field) { return field.value; });
      var baseline = Array.from(fields(form), function (field) { return field.getAttribute('data-saved-value'); });
      window.sessionStorage.setItem(key, JSON.stringify({ values: values, baseline: baseline, inFlight: form.reviewInFlight }));
      return true;
    } catch (err) {
      return false;
    }
  }

  function restoreDraft(form) {
    var key = draftKey(form);
    if (!key) {
      return;
    }
    try {
      var saved = JSON.parse(window.sessionStorage.getItem(key));
      if (!saved) {
        return;
      }
      var fs = fields(form);
      if (!Array.isArray(saved.values) || !Array.isArray(saved.baseline) ||
          saved.values.length !== fs.length || saved.baseline.length !== fs.length) {
        window.sessionStorage.removeItem(key);
        return;
      }
      var matches = function (values) {
        return Array.from(fs).every(function (field, i) { return field.value === values[i]; });
      };
      if (matches(saved.values)) {
        window.sessionStorage.removeItem(key);
        return;
      }
      if (!matches(saved.baseline) && (!Array.isArray(saved.inFlight) ||
          saved.inFlight.length !== fs.length || !matches(saved.inFlight))) {
        window.sessionStorage.removeItem(key);
        say(form, 'The answer changed after this tab’s draft. The saved version is shown.', true);
        return;
      }
      for (var i = 0; i < fs.length; i++) {
        fs[i].value = saved.values[i];
      }
      say(form, 'Unsaved changes restored in this tab.');
    } catch (err) {
      // Some frames do not allow browser storage.
    }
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

  function saveCurrent(form, leaving) {
    if (form.reviewSave) {
      return form.reviewSave.then(function (result) {
        return result ? saveCurrent(form, leaving) : false;
      });
    }
    return dirty(form) ? save(form, null, leaving).then(function (result) {
      return result ? saveCurrent(form, leaving) : false;
    }) : Promise.resolve(true);
  }

  function save(form, submitter, leaving) {
    var submitted = body(form, submitter);
    var prior = form.reviewSave || Promise.resolve();
    var pending = prior.then(function () {
      return send(form, submitted, leaving);
    }).then(function (result) {
      if (form.reviewSave === pending) {
        form.reviewSave = null;
      }
      return result;
    });
    form.reviewSave = pending;
    return pending;
  }

  function send(form, submitted, leaving) {
    form.reviewInFlight = Array.from(fields(form), function (field) { return submitted.get(field.name); });
    say(form, 'Saving');
    return fetch(form.action, {
      method: 'POST',
      body: submitted,
      credentials: 'same-origin',
      keepalive: !!leaving && submitted.toString().length <= 64 * 1024,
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
      markSaved(form, submitted);
      var key = draftKey(form);
      if (key && !dirty(form)) {
        try {
          window.sessionStorage.removeItem(key);
        } catch (err) {
          // The server already saved the text.
        }
      }
      var now = new Date();
      var time = now.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
      say(form, dirty(form) ? 'Unsaved changes' : 'Saved ' + time);
      return out;
    }).catch(function (err) {
      say(form, 'Not saved: ' + err.message + '. Use the button to try again.', true);
      return null;
    }).finally(function () {
      form.reviewInFlight = null;
    });
  }

  function setupForm(form) {
    markSaved(form);
    restoreDraft(form);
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
