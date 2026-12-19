/* Discovery page helpers. Pages work without this file; it only adds conveniences.
   Build slices add their scripts as pages/<slice>.js, which the layout loads after this
   one in name order. */
(function () {
  'use strict';

  // Client text size (A- / A+). The size is kept in localStorage when the frame allows
  // storage; a sandboxed frame without storage still changes size for the visit.
  var key = 'discovery.textSize';
  var min = -1;
  var max = 2;

  function readSize() {
    try {
      var n = parseInt(window.localStorage.getItem(key) || '0', 10);
      return isNaN(n) ? 0 : Math.max(min, Math.min(max, n));
    } catch (e) {
      return 0;
    }
  }

  function writeSize(n) {
    try {
      window.localStorage.setItem(key, String(n));
    } catch (e) {
      /* no storage in this frame */
    }
  }

  function applySize(n) {
    var root = document.documentElement;
    if (n === 0) {
      root.removeAttribute('data-text-size');
    } else {
      root.setAttribute('data-text-size', String(n));
    }
    var buttons = document.querySelectorAll('[data-text-size-step]');
    for (var i = 0; i < buttons.length; i++) {
      var up = buttons[i].getAttribute('data-text-size-step') === 'up';
      var atEnd = up ? n >= max : n <= min;
      buttons[i].setAttribute('aria-disabled', atEnd ? 'true' : 'false');
    }
  }

  function setupTextSize() {
    var box = document.querySelector('[data-text-size-control]');
    if (!box) {
      return;
    }
    var size = readSize();
    applySize(size);
    box.hidden = false;
    box.addEventListener('click', function (ev) {
      var btn = ev.target.closest('[data-text-size-step]');
      if (!btn) {
        return;
      }
      var next = size + (btn.getAttribute('data-text-size-step') === 'up' ? 1 : -1);
      if (next < min || next > max) {
        return;
      }
      size = next;
      applySize(size);
      writeSize(size);
    });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', setupTextSize);
  } else {
    setupTextSize();
  }
})();
