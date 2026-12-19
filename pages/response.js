/* The response page (slice G): Open in the editor asks the Togavsu page that frames this
   module to open the working copy in its editor. The frame bridge checks that the viewer
   may edit the file. Without the bridge the working copy is still in the matter's
   Documents. */
(function () {
  'use strict';

  function setup() {
    var buttons = document.querySelectorAll('[data-editor-file]');
    for (var i = 0; i < buttons.length; i++) {
      buttons[i].addEventListener('click', function (ev) {
        var id = ev.currentTarget.getAttribute('data-editor-file');
        if (!id || !window.parent || window.parent === window) {
          return;
        }
        window.parent.postMessage({ type: 'togavsu:editor.open', file_id: id }, '*');
      });
    }
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', setup);
  } else {
    setup();
  }
})();
