/* Answers received (slice I): the Print the list button. Without scripts the button
   stays hidden and the browser's print works the same way. */
(function () {
  'use strict';
  var buttons = document.querySelectorAll('[data-received-print]');
  for (var i = 0; i < buttons.length; i++) {
    buttons[i].hidden = false;
    buttons[i].addEventListener('click', function () {
      window.print();
    });
  }
})();
