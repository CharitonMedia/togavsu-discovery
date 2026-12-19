/* Slice D (portal): the client pages' helpers. Every page works without this file;
   it adds autosave (blur, Next, Back and leaving the page) with ordered saves,
   uploads by drag and drop or the phone camera, local times, the instructions
   panel and print buttons. */
(function () {
  'use strict';

  function onReady(fn) {
    if (document.readyState === 'loading') {
      document.addEventListener('DOMContentLoaded', fn);
    } else {
      fn();
    }
  }

  function csrfToken() {
    var el = document.querySelector('input[name="csrf"]');
    return el ? el.value : '';
  }

  // Times: show each stored time in the phone's time zone.
  function localTime(iso, kind) {
    var d = new Date(iso);
    if (isNaN(d.getTime())) {
      return '';
    }
    var clock = d.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
    if (kind === 'clock') {
      return clock;
    }
    return d.toLocaleDateString([], { month: 'short', day: 'numeric', year: 'numeric' }) + ' at ' + clock;
  }

  function timeElement(iso, kind) {
    var t = document.createElement('time');
    t.setAttribute('datetime', iso);
    t.setAttribute('data-portal-time', kind);
    t.textContent = localTime(iso, kind);
    return t;
  }

  function localizeTimes(root) {
    var list = root.querySelectorAll('time[data-portal-time]');
    for (var i = 0; i < list.length; i++) {
      var text = localTime(list[i].getAttribute('datetime'), list[i].getAttribute('data-portal-time'));
      if (text) {
        list[i].textContent = text;
      }
    }
  }

  function setupPrint() {
    document.addEventListener('click', function (ev) {
      if (ev.target.closest('[data-portal-print]')) {
        window.print();
      }
    });
  }

  function openPanel(id) {
    var el = document.getElementById(id);
    if (el && el.tagName === 'DETAILS') {
      el.open = true;
    }
  }

  function setupInstructions() {
    document.addEventListener('click', function (ev) {
      var a = ev.target.closest('[data-portal-open]');
      if (a) {
        openPanel(a.getAttribute('data-portal-open'));
      }
    });
    if (window.location.hash === '#instructions') {
      openPanel('instructions');
    }
  }

  // Status marks drawn the same way as the page's badge block.
  var words = { none: 'Not started', progress: 'In progress', attention: 'Needs attention', done: 'Done', overdue: 'Overdue' };

  function badge(status, word) {
    var b = document.createElement('span');
    b.className = 'badge st-' + status;
    var mark = document.createElement('span');
    mark.className = 'badge-mark';
    mark.setAttribute('aria-hidden', 'true');
    b.appendChild(mark);
    b.appendChild(document.createTextNode(word || words[status] || words.none));
    return b;
  }

  function para(text, cls) {
    var p = document.createElement('p');
    if (cls) {
      p.className = cls;
    }
    p.textContent = text;
    return p;
  }

  // Autosave.

  var lastSaved = new WeakMap();
  var pendingSaves = new WeakMap();
  var inFlightAnswers = new WeakMap();
  var pendingUploads = new Map();
  var failedUploads = new Map();

  function formBody(form) {
    var data = new FormData(form);
    var out = new URLSearchParams();
    data.forEach(function (v, k) {
      if (k !== '_return') {
        out.append(k, v);
      }
    });
    return out.toString();
  }

  function draftKey(form) {
    var user = form.closest('[data-portal]').getAttribute('data-portal-user');
    return user && JSON.stringify(['discovery-client-answer', user, new URL(form.action).pathname]);
  }

  function answerSnapshot(body) {
    var fields = new URLSearchParams(body);
    var na = fields.get('not_applicable') === 'true';
    return JSON.stringify([fields.get('answer') || '', na, na ? (fields.get('not_applicable_reason') || '').trim() : '']);
  }

  function clearAnswerDraft(form) {
    var key = draftKey(form);
    if (key) {
      try {
        window.sessionStorage.removeItem(key);
      } catch (err) {
        // Some frames do not allow tab storage.
      }
    }
  }

  function storeAnswerDraft(form) {
    var values = answerSnapshot(formBody(form));
    var baseline = answerSnapshot(lastSaved.get(form));
    if (values === baseline && !pendingSaves.has(form)) {
      clearAnswerDraft(form);
      return true;
    }
    var key = draftKey(form);
    if (!key) {
      return false;
    }
    try {
      window.sessionStorage.setItem(key, JSON.stringify({ values: values, baseline: baseline, inFlight: inFlightAnswers.get(form) }));
      return true;
    } catch (err) {
      return false;
    }
  }

  function restoreAnswerDraft(form) {
    var key = draftKey(form);
    if (!key) {
      return;
    }
    try {
      var draft = JSON.parse(window.sessionStorage.getItem(key));
      if (!draft) {
        return;
      }
      var saved = answerSnapshot(lastSaved.get(form));
      if (saved === draft.values) {
        window.sessionStorage.removeItem(key);
      } else if (saved === draft.baseline || saved === draft.inFlight) {
        var values = JSON.parse(draft.values);
        if (Array.isArray(values) && values.length === 3) {
          form.elements.namedItem('answer').value = values[0];
          form.querySelector('[data-portal-na]').checked = values[1];
          form.elements.namedItem('not_applicable_reason').value = values[2];
          say(form, 'Your unsaved answer was restored in this tab.', false);
        }
      } else {
        window.sessionStorage.removeItem(key);
        say(form, 'The saved answer changed. This tab’s older draft was not applied.', true);
      }
    } catch (err) {
      // Some frames do not allow tab storage.
    }
  }

  function say(form, text, isError) {
    var line = form.querySelector('[data-portal-saved]');
    if (!line) {
      return;
    }
    line.classList.toggle('portal-saved-error', !!isError);
    line.textContent = text;
  }

  function showSaved(form, out) {
    var line = form.querySelector('[data-portal-saved]');
    if (line) {
      line.classList.remove('portal-saved-error');
      line.textContent = 'Saved at ';
      line.appendChild(timeElement(out.saved_at || new Date().toISOString(), 'clock'));
    }
    var card = form.closest('.portal-request');
    if (!card) {
      return;
    }
    var holder = card.querySelector('[data-portal-badge]');
    if (holder && out.status) {
      holder.textContent = '';
      holder.appendChild(badge(out.status, out.status_word));
    }
    var check = card.querySelector('[data-portal-check]');
    if (check) {
      check.textContent = '';
      var msg = out.not_applicable ? 'You said this one does not apply to you.' : out.validation_message;
      if (msg) {
        var tone = out.validation_status === 'pass' || out.not_applicable ? 'done' : 'attention';
        if (out.validation_status === 'unchecked') {
          tone = 'info';
          msg = 'We could not check this answer just now. Your lawyer\u2019s office will look at it.';
        }
        var box = document.createElement('div');
        box.className = 'notice notice-' + tone;
        box.appendChild(para(msg));
        if (out.validation_missing && !out.not_applicable) {
          var miss = para(' ' + out.validation_missing, 'portal-missing');
          var label = document.createElement('strong');
          label.textContent = 'Missing:';
          miss.insertBefore(label, miss.firstChild);
          box.appendChild(miss);
        }
        check.appendChild(box);
      }
    }
    updateOverview(card.id, out.status);
  }

  // Keep the overview strip and the "still needs an answer" chips in step.
  function updateOverview(anchor, status) {
    if (!anchor || !status) {
      return;
    }
    var cells = document.querySelectorAll('.strip-cells a[href="#' + anchor + '"]');
    for (var i = 0; i < cells.length; i++) {
      var li = cells[i].closest('li');
      var number = cells[i].querySelector('.cell-num');
      var label = 'Question ' + (number ? number.textContent : '') + ': ' + (words[status] || words.none);
      if (li) {
        li.className = 'cell st-' + status;
      }
      cells[i].setAttribute('title', label);
      var sr = cells[i].querySelector('.sr');
      if (sr) {
        sr.textContent = label;
      }
    }
    var list = document.querySelector('[data-portal-todo]');
    if (!list) {
      return;
    }
    var chip = list.querySelector('a[href="#' + anchor + '"]');
    if (chip) {
      chip.closest('li').hidden = status === 'done';
      chip.className = 'chip st-' + status;
      chip.querySelector('.sr').textContent = ': ' + (words[status] || words.none);
    }
    var left = list.querySelectorAll('li:not([hidden])').length;
    list.hidden = left === 0;
    var outstanding = left + (left === 1 ? ' question still needs an answer' : ' questions still need an answer');
    var intro = document.querySelector('.portal-overview .todo-intro');
    if (intro) {
      intro.textContent = left === 0 ? 'Every question has an answer. Look them over, then send them at the end of the page.' :
        outstanding + ':';
    }
    var sendTodo = document.querySelector('[data-portal-send-todo]');
    if (sendTodo) {
      sendTodo.hidden = left === 0;
      sendTodo.textContent = outstanding + '. You can send now and add more later, or finish them first.';
    }
  }

  // Each form sends one request at a time. A save only confirms the snapshot it sent.
  function save(form, opts) {
    opts = opts || {};
    var prior = pendingSaves.get(form);
    if (prior) {
      return prior.then(function () { return save(form, opts); });
    }
    var body = formBody(form);
    var na = form.querySelector('[data-portal-na]');
    var reason = form.querySelector('[name="not_applicable_reason"]');
    if (na && na.checked && reason && !reason.value.trim()) {
      say(form, 'Add a short reason why it does not apply, then it saves.', true);
      return Promise.resolve(false);
    }
    if (!opts.force && lastSaved.get(form) === body) {
      clearAnswerDraft(form);
      return Promise.resolve(true);
    }
    var url = form.getAttribute('action');
    var headers = { 'Content-Type': 'application/x-www-form-urlencoded', 'Accept': 'application/json', 'X-CSRF-Token': csrfToken() };
    say(form, 'Saving…', false);
    inFlightAnswers.set(form, answerSnapshot(body));
    var pending = fetch(url, { method: 'POST', headers: headers, body: body, credentials: 'same-origin', keepalive: !!opts.keepalive && body.length <= 64 * 1024 })
      .then(function (res) {
        return res.json().then(function (j) {
          if (!res.ok || !j.saved_at) {
            throw new Error(j.message || 'This did not save. Try again.');
          }
          lastSaved.set(form, body);
          if (formBody(form) === body) {
            clearAnswerDraft(form);
            showSaved(form, j);
          } else {
            say(form, 'Changes waiting to save.', false);
          }
          return true;
        });
      })
      .catch(function (err) {
        say(form, navigator.onLine ? err.message : 'This has not saved yet. Keep this page open and reconnect to save.', true);
        return false;
      })
      .then(function (saved) {
        pendingSaves.delete(form);
        inFlightAnswers.delete(form);
        return saved;
      });
    pendingSaves.set(form, pending);
    return pending;
  }

  function saveAll(opts) {
    var forms = document.querySelectorAll('form[data-autosave]');
    var pending = [];
    for (var i = 0; i < forms.length; i++) {
      pending.push(save(forms[i], opts));
    }
    return Promise.all(pending);
  }

  function setupAutosave() {
    var forms = document.querySelectorAll('form[data-autosave]');
    if (!forms.length) {
      return;
    }
    for (var i = 0; i < forms.length; i++) {
      lastSaved.set(forms[i], formBody(forms[i]));
      restoreAnswerDraft(forms[i]);
      forms[i].addEventListener('submit', function (ev) {
        ev.preventDefault();
        save(ev.currentTarget, { force: true });
      });
    }
    document.addEventListener('focusout', function (ev) {
      var form = ev.target.closest && ev.target.closest('form[data-autosave]');
      if (form && (ev.target.tagName === 'TEXTAREA' || ev.target.tagName === 'INPUT')) {
        save(form);
      }
    });
    document.addEventListener('change', function (ev) {
      if (!ev.target.matches || !ev.target.matches('[data-portal-na]')) {
        return;
      }
      var form = ev.target.closest('form[data-autosave]');
      var reason = form && form.querySelector('[name="not_applicable_reason"]');
      if (ev.target.checked && reason && !reason.value.trim()) {
        reason.focus();
        return;
      }
      save(form);
    });
    document.addEventListener('click', function (ev) {
      var nav = ev.target.closest('[data-portal-nav]');
      if (!nav) {
        return;
      }
      var card = nav.closest('.portal-request');
      var form = card && card.querySelector('form[data-autosave]');
      if (form) {
        save(form);
      }
    });
    window.addEventListener('online', function () { saveAll({}); });

    var send = document.querySelector('form[data-portal-send]');
    if (send) {
      var sendButton = send.querySelector('button[type="submit"]');
      var sendStatus = send.querySelector('[data-portal-send-status]');
      function confirmAnswers() {
        return Promise.all([saveAll({}), Promise.all(Array.from(pendingUploads.values()))]).then(function (work) {
          var results = work[0];
          if (!results.every(Boolean)) {
            return false;
          }
          if (pendingUploads.size) {
            return confirmAnswers();
          }
          if (failedUploads.size) {
            return false;
          }
          return Array.prototype.every.call(forms, function (form) {
            return lastSaved.get(form) === formBody(form) && !pendingSaves.has(form);
          }) || confirmAnswers();
        });
      }
      send.addEventListener('submit', function (ev) {
        ev.preventDefault();
        if (sendButton.disabled) {
          return;
        }
        sendButton.disabled = true;
        sendStatus.textContent = 'Checking that your answers are saved.';
        confirmAnswers().then(function (saved) {
          if (saved) {
            send.submit();
          } else {
            sendButton.disabled = false;
            sendStatus.textContent = 'Check any answers that could not save, and retry or remove failed uploads before sending.';
          }
        });
      });
    }
    window.addEventListener('beforeunload', function (ev) {
      if (!Array.prototype.map.call(forms, storeAnswerDraft).every(Boolean)) {
        ev.preventDefault();
        ev.returnValue = '';
      }
    });
    window.addEventListener('pagehide', function () {
      Array.prototype.forEach.call(forms, storeAnswerDraft);
      saveAll({ keepalive: true });
    });
    document.addEventListener('visibilitychange', function () {
      if (document.visibilityState === 'hidden') {
        Array.prototype.forEach.call(forms, storeAnswerDraft);
        saveAll({ keepalive: true });
      }
    });
  }

  // Uploads: each file goes by itself to the request's upload address. After the
  // answers are sent, each one is also handed in as something new for the request.

  function sendFile(box, file) {
    var headers = { 'Accept': 'application/json', 'X-CSRF-Token': csrfToken() };
    var data = new FormData();
    data.append('file', file, file.name);
    return fetch(box.getAttribute('data-portal-upload'), { method: 'POST', headers: headers, body: data, credentials: 'same-origin' })
      .then(function (res) {
        return res.json().then(function (j) {
          if (!res.ok) {
            throw new Error((j && j.message) || 'The file did not send.');
          }
          return j;
        });
      })
      .then(function (j) {
        var supURL = box.getAttribute('data-portal-supplement');
        if (!supURL) {
          return j;
        }
        var body = JSON.stringify({ question_id: box.getAttribute('data-portal-question'), answer_text: '', files: [j.file_id] });
        return fetch(supURL, {
          method: 'POST', credentials: 'same-origin', body: body,
          headers: { 'Content-Type': 'application/json', 'Accept': 'application/json', 'X-CSRF-Token': csrfToken() }
        }).then(function (res) {
          if (!res.ok) {
            return res.json().catch(function () { return {}; }).then(function (problem) {
              throw new Error(problem.message || 'The file uploaded, but the supplement did not send.');
            });
          }
          j.supplement = true;
          return j;
        });
      });
  }

  function listFile(box, j) {
    var section = box.closest('.portal-files');
    var list = section && section.querySelector('[data-portal-files]');
    if (!list) {
      return;
    }
    var li = document.createElement('li');
    var name = document.createElement('span');
    name.className = 'portal-file-name';
    name.textContent = j.name;
    var when = document.createElement('span');
    when.className = 'portal-file-time';
    when.appendChild(document.createTextNode('sent '));
    when.appendChild(timeElement(j.uploaded_at || new Date().toISOString(), 'full'));
    if (j.supplement) {
      when.appendChild(document.createTextNode(', after your answers'));
    }
    li.appendChild(name);
    li.appendChild(document.createTextNode(' '));
    li.appendChild(when);
    list.appendChild(li);
    var none = section.querySelector('[data-portal-files-none]');
    if (none) {
      none.hidden = true;
    }
  }

  function upload(box, files) {
    var status = box.querySelector('[data-portal-upload-status]');
    var failures = box.querySelector('[data-portal-upload-failures]');
    var list = Array.prototype.slice.call(files || []);
    if (!list.length) {
      return;
    }
    var prior = pendingUploads.get(box) || Promise.resolve();
    var batch = prior.then(async function () {
      var failed = failedUploads.get(box) || new Map();
      failures.textContent = '';
      failures.hidden = true;
      var sent = 0;
      for (var i = 0; i < list.length; i++) {
        var file = list[i];
        // The picker creates a new File object when the client selects a failed file again.
        var key = JSON.stringify([file.name, file.size, file.lastModified, file.type]);
        status.textContent = 'Sending ' + file.name + (list.length > 1 ? ' (' + (i + 1) + ' of ' + list.length + ')' : '') + '\u2026';
        var result;
        try {
          result = await sendFile(box, file);
        } catch (err) {
          failed.set(key, { name: file.name, message: err.message });
          continue;
        }
        failed.delete(key);
        sent++;
        listFile(box, result);
      }
      if (failed.size) {
        failedUploads.set(box, failed);
        status.textContent = 'Some files were not sent. Choose them again to retry, or remove them from this list.';
        failed.forEach(function (failure, key) {
          var item = document.createElement('li');
          item.textContent = failure.name + ': ' + failure.message + ' ';
          var remove = document.createElement('button');
          remove.type = 'button';
          remove.className = 'btn btn-secondary';
          remove.textContent = 'Remove failed upload';
          remove.setAttribute('aria-label', 'Remove failed upload: ' + failure.name);
          remove.addEventListener('click', function () {
            failed.delete(key);
            var next = item.nextElementSibling || item.previousElementSibling;
            item.remove();
            if (next) {
              next.querySelector('button').focus();
            } else {
              failedUploads.delete(box);
              failures.hidden = true;
              status.textContent = 'No failed uploads remaining.';
              box.querySelector('input[data-portal-file]').focus();
            }
          });
          item.appendChild(remove);
          failures.appendChild(item);
        });
        failures.hidden = false;
      } else {
        failedUploads.delete(box);
        status.textContent = sent === 1 ? 'Sent 1 file.' : 'Sent ' + sent + ' files.';
      }
    }).finally(function () {
      if (pendingUploads.get(box) === batch) {
        pendingUploads.delete(box);
      }
    });
    pendingUploads.set(box, batch);
  }

  function setupUploads() {
    var boxes = document.querySelectorAll('[data-portal-upload]');
    for (var i = 0; i < boxes.length; i++) {
      (function (box) {
        var drop = box.querySelector('[data-portal-drop]');
        box.addEventListener('change', function (ev) {
          if (ev.target.matches('[data-portal-file]')) {
            upload(box, ev.target.files);
            ev.target.value = '';
          }
        });
        if (!drop) {
          return;
        }
        drop.addEventListener('dragover', function (ev) {
          ev.preventDefault();
          drop.classList.add('portal-drop-over');
        });
        drop.addEventListener('dragleave', function () { drop.classList.remove('portal-drop-over'); });
        drop.addEventListener('drop', function (ev) {
          ev.preventDefault();
          drop.classList.remove('portal-drop-over');
          upload(box, ev.dataTransfer && ev.dataTransfer.files);
        });
      })(boxes[i]);
    }
  }

  onReady(function () {
    setupPrint();
    if (!document.querySelector('[data-portal]')) {
      return;
    }
    localizeTimes(document);
    setupInstructions();
    setupAutosave();
    setupUploads();
  });
})();
