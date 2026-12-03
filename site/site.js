/*
 * The page's own behaviour. Without JavaScript every scene is on the page,
 * one after another under its part, and the rail beside them is a list of
 * links; with it, each part shows one scene at a time.
 *
 * A scene that plays to its end moves on to the next one in its part, so a
 * visitor who just watches sees the whole part. Once somebody picks a scene
 * it stays where they put it. Every scene has an address (#vrk-06), so a
 * link can open one.
 */
(function () {
  'use strict';

  function boot() {
    var open = {};

    [].forEach.call(document.querySelectorAll('.explorer'), function (ex) {
      var scenes = [].slice.call(ex.querySelectorAll('.stage > .scene'));
      var links = [].slice.call(ex.querySelectorAll('.rail-list a'));
      if (!scenes.length || scenes.length !== links.length) return;
      var rail = ex.querySelector('.rail'), list = ex.querySelector('.rail-list');
      var toggle = ex.querySelector('.rail-toggle'), pager = ex.querySelector('.pager');
      var stage = ex.querySelector('.stage'), pos = pager.querySelector('.pos');
      var current = -1, chosen = false;

      ex.classList.add('ex-on');
      toggle.hidden = false;
      toggle.setAttribute('aria-expanded', 'false');
      pager.hidden = false;

      function show(i, by) {
        current = i;
        scenes.forEach(function (s, k) { s.hidden = k !== i; });
        links.forEach(function (a, k) {
          if (k === i) a.setAttribute('aria-current', 'true'); else a.removeAttribute('aria-current');
        });
        pos.textContent = (i + 1) + ' ' + pos.getAttribute('data-of') + ' ' + scenes.length;
        // Keep the chosen link in sight inside the rail, without moving the page.
        var a = links[i];
        if (a.offsetTop < list.scrollTop) list.scrollTop = a.offsetTop - 8;
        else if (a.offsetTop + a.offsetHeight > list.scrollTop + list.clientHeight) list.scrollTop = a.offsetTop + a.offsetHeight - list.clientHeight + 8;
        var wrap = scenes[i].querySelector('.an-wrap');
        if (wrap) wrap.dispatchEvent(new CustomEvent('an:restart'));
        if (!by) return;
        chosen = true;
        rail.classList.remove('open');
        toggle.setAttribute('aria-expanded', 'false');
        if (history.replaceState) history.replaceState(null, '', '#' + scenes[i].id);
        var top = stage.getBoundingClientRect().top;
        if (by === 'jump' || top < 0 || top > window.innerHeight * 0.5) stage.scrollIntoView({ block: 'start' });
      }

      scenes.forEach(function (s, k) {
        open[s.id] = function () { show(k, 'jump'); };
        links[k].addEventListener('click', function (e) { e.preventDefault(); show(k, 'pick'); });
        var wrap = s.querySelector('.an-wrap');
        if (wrap) wrap.addEventListener('an:loop', function () {
          if (!chosen && k === current) show((k + 1) % scenes.length);
        });
      });
      pager.querySelector('.prev').addEventListener('click', function () { show((current - 1 + scenes.length) % scenes.length, 'pick'); });
      pager.querySelector('.next').addEventListener('click', function () { show((current + 1) % scenes.length, 'pick'); });
      toggle.addEventListener('click', function () {
        toggle.setAttribute('aria-expanded', rail.classList.toggle('open') ? 'true' : 'false');
      });
      show(0);
    });

    // A link to a scene, from the address bar or from the page, opens it.
    function fromHash() {
      var f = open[location.hash.slice(1)];
      if (f) f();
    }
    window.addEventListener('hashchange', fromHash);
    fromHash();

    // The bar under the hero says which part is on screen.
    var marks = [].slice.call(document.querySelectorAll('.secnav a'));
    if (marks.length && 'IntersectionObserver' in window) {
      var seen = new IntersectionObserver(function (entries) {
        entries.forEach(function (e) {
          if (!e.isIntersecting) return;
          marks.forEach(function (a) { a.classList.toggle('on', a.getAttribute('href') === '#' + e.target.id); });
        });
      }, { rootMargin: '-35% 0px -60% 0px' });
      marks.forEach(function (a) {
        var el = document.getElementById(a.getAttribute('href').slice(1));
        if (el) seen.observe(el);
      });
    }
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', boot); else boot();
})();
