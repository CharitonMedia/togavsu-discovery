/* Firm checklists and local rules (slice K2): drag and drop on the file fields. Every
   form works without this file; it only lets a file be dropped on the box around the
   file field, and sends a dropped checklist straight to its preview. */
(function () {
  'use strict';

  function setup(zone) {
    var input = zone.querySelector('input[type="file"]');
    var chosen = zone.querySelector('[data-checklists-chosen]');
    var form = zone.closest('form');
    if (!input || !form) {
      return;
    }

    function show() {
      if (chosen) {
        chosen.textContent = input.files && input.files.length ? 'Chosen: ' + input.files[0].name : '';
      }
    }

    input.addEventListener('change', show);
    zone.addEventListener('dragover', function (ev) {
      ev.preventDefault();
      zone.classList.add('is-over');
    });
    zone.addEventListener('dragleave', function () {
      zone.classList.remove('is-over');
    });
    zone.addEventListener('drop', function (ev) {
      ev.preventDefault();
      zone.classList.remove('is-over');
      var files = ev.dataTransfer && ev.dataTransfer.files;
      if (!files || files.length === 0) {
        return;
      }
      try {
        input.files = files;
      } catch (e) {
        return; /* an old browser: the file picker still works */
      }
      show();
      if (form.hasAttribute('data-checklists-autosubmit') && form.checkValidity()) {
        if (typeof form.requestSubmit === 'function') {
          form.requestSubmit();
        } else {
          form.submit();
        }
      }
    });
  }

  function init() {
    var zones = document.querySelectorAll('[data-checklists-zone]');
    for (var i = 0; i < zones.length; i++) {
      setup(zones[i]);
    }
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
