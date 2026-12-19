// Slice K (setup): template uploads go with the frame's CSRF token in a header, the way
// the core takes a file, then the page comes back with the result. Without this script
// the form still posts.
(function () {
  'use strict';
  function csrf(form) {
    var el = form.querySelector('input[name="csrf"]');
    return el ? el.value : '';
  }
  function each(list, fn) {
    for (var i = 0; i < list.length; i++) {
      fn(list[i]);
    }
  }
  each(document.querySelectorAll('form[data-setup-upload]'), function (form) {
    form.addEventListener('submit', function (ev) {
      if (!window.fetch || !window.FormData) {
        return;
      }
      ev.preventDefault();
      var status = form.querySelector('[data-setup-status]');
      var button = form.querySelector('button[type="submit"]');
      var data = new FormData(form);
      data.delete('_return');
      if (status) {
        status.textContent = 'Uploading the template.';
      }
      if (button) {
        button.disabled = true;
      }
      fetch(form.getAttribute('action'), {
        method: 'POST', body: data, credentials: 'same-origin',
        headers: { 'Accept': 'application/json', 'X-CSRF-Token': csrf(form) }
      }).then(function (res) {
        return res.json().then(function (j) {
          if (!res.ok) {
            throw new Error((j && j.message) || 'The template did not upload.');
          }
          return j;
        });
      }).then(function (j) {
        var back = form.getAttribute('data-setup-return') || window.location.href;
        window.location.assign(back + (back.indexOf('?') < 0 ? '?' : '&') + 'message=' + encodeURIComponent(j.message || 'Template saved'));
      }).catch(function (err) {
        if (status) {
          status.textContent = err.message;
        }
        if (button) {
          button.disabled = false;
        }
      });
    });
  });
}());
