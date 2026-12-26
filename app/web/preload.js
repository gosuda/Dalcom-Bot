window.addEventListener('flutter-first-frame', function () {
  var el = document.getElementById('dalbang-preload');
  if (!el) return;
  el.style.opacity = '0';
  setTimeout(function () {
    el.remove();
  }, 200);
});
