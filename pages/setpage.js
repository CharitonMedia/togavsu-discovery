/* Slice B (setpage): the Copy link button on a set's Client tab. Without this file the
   link stays in a read-only field the person can select and copy. */
(function () {
  'use strict';

  function fullAddress(path) {
    try {
      return new URL(path, window.location.href).href;
    } catch (e) {
      return path;
    }
  }

  function setup() {
    var fields = document.querySelectorAll('[data-setpage-link]');
    for (var i = 0; i < fields.length; i++) {
      fields[i].value = fullAddress(fields[i].value);
    }
    var buttons = document.querySelectorAll('[data-setpage-copy]');
    for (var j = 0; j < buttons.length; j++) {
      buttons[j].hidden = false;
      buttons[j].addEventListener('click', copy);
    }
  }

  function say(field, text) {
    var out = document.querySelector('[data-setpage-copied]');
    if (out) {
      out.textContent = text;
    }
  }

  function selectField(field) {
    field.focus();
    field.select();
    try {
      field.setSelectionRange(0, field.value.length);
    } catch (e) {
      /* some fields don't take a range */
    }
  }

  function copy(ev) {
    var field = document.getElementById(ev.currentTarget.getAttribute('data-setpage-copy'));
    if (!field) {
      return;
    }
    var fallback = function () {
      selectField(field);
      var ok = false;
      try {
        ok = document.execCommand('copy');
      } catch (e) {
        ok = false;
      }
      say(field, ok ? 'Link copied.' : 'The link is selected. Press Ctrl+C, or Command+C on a Mac, to copy it.');
    };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(field.value).then(function () {
        say(field, 'Link copied.');
      }, fallback);
      return;
    }
    fallback();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', setup);
  } else {
    setup();
  }
})();
