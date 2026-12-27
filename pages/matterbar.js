/* Slice A (matterbar): the deadlines page. A date past the deadline it would displace
   is a late override (C02): the change form then asks for the acknowledgement and the
   reason, and the handler refuses the override without them. Pages work without this
   file; the handler is the rule, this only shows the fields when the date is late. */
(function () {
  'use strict';

  var forms = document.querySelectorAll('form.matterbar-override[data-late-when]');
  for (var i = 0; i < forms.length; i++) wire(forms[i]);

  function wire(form) {
    var input = form.querySelector('input[type="date"]');
    var late = form.querySelector('.matterbar-late');
    var threshold = form.getAttribute('data-late-threshold');
    var before = form.getAttribute('data-late-when') === 'before';
    if (!input || !late || !threshold) return;
    var ack = late.querySelector('input[name="acknowledge"]');
    var reason = late.querySelector('textarea[name="reason"]');

    function update() {
      var value = input.value;
      var isLate = value !== '' && (before ? value < threshold : value > threshold);
      late.hidden = !isLate;
      if (ack) ack.required = isLate;
      if (reason) reason.required = isLate;
      if (!isLate && ack) ack.checked = false;
    }

    input.addEventListener('input', update);
    input.addEventListener('change', update);
    update();
  }
})();
