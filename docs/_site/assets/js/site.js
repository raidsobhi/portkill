(function () {
  'use strict';

  /* ── Theme toggle ─────────────────────────────────────────────────────── */
  var root = document.documentElement;
  var themeBtn = document.querySelector('.theme-toggle');
  if (themeBtn) {
    var mq = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null;
    function theme() { return root.dataset.theme || (mq && mq.matches ? 'dark' : 'light'); }
    function themeLabel() {
      themeBtn.setAttribute('aria-label', theme() === 'dark' ? 'Switch to light mode' : 'Switch to dark mode');
    }
    themeLabel();
    if (mq && mq.addEventListener) mq.addEventListener('change', themeLabel);
    themeBtn.addEventListener('click', function () {
      var next = theme() === 'dark' ? 'light' : 'dark';
      root.dataset.theme = next;
      try { localStorage.setItem('portkill-theme', next); } catch (e) {}
      themeLabel();
    });
  }

  /* ── Mobile navigation ───────────────────────────────────────────────── */
  var menu = document.querySelector('.menu');
  function closeNav() {
    document.body.classList.remove('nav-open');
    if (menu) {
      menu.setAttribute('aria-expanded', 'false');
      menu.setAttribute('aria-label', 'Open navigation');
    }
  }
  if (menu) {
    menu.addEventListener('click', function () {
      var open = document.body.classList.toggle('nav-open');
      menu.setAttribute('aria-expanded', String(open));
      menu.setAttribute('aria-label', open ? 'Close navigation' : 'Open navigation');
    });
    document.addEventListener('click', function (e) {
      if (!document.body.classList.contains('nav-open')) return;
      if (!e.target || !e.target.closest) return closeNav();
      if (!e.target.closest('.side') && !e.target.closest('.menu')) closeNav();
    });
    Array.prototype.forEach.call(document.querySelectorAll('.side a'), function (a) {
      a.addEventListener('click', closeNav);
    });
  }

  /* ── Copy buttons ────────────────────────────────────────────────────── */
  Array.prototype.forEach.call(document.querySelectorAll('div.highlighter-rouge'), function (box) {
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'copy';
    btn.textContent = 'Copy';
    btn.setAttribute('aria-label', 'Copy code to clipboard');
    btn.addEventListener('click', function () {
      var lines = box.querySelector('pre').innerText.split('\n');
      var cmds = lines.filter(function (l) { return l.indexOf('$ ') === 0; });
      var text = cmds.length
        ? cmds.map(function (l) { return l.slice(2); }).join('\n')
        : lines.join('\n').trim();
      function done(ok) {
        btn.textContent = ok ? 'Copied' : 'Blocked';
        btn.classList.toggle('done', ok);
        setTimeout(function () { btn.textContent = 'Copy'; btn.classList.remove('done'); }, 1500);
      }
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(function () { done(true); }, function () { done(false); });
      } else {
        var ta = document.createElement('textarea');
        ta.value = text;
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        var ok = false;
        try { ok = document.execCommand('copy'); } catch (e) {}
        ta.remove();
        done(ok);
      }
    });
    box.appendChild(btn);
  });

  /* ── Search ──────────────────────────────────────────────────────────── */
  var q = document.getElementById('q');
  var hits = document.getElementById('hits');
  var index = null, sel = -1, timer = null;

  function load() {
    if (index) return Promise.resolve(index);
    return fetch(q.dataset.index).then(function (r) { return r.json(); }).then(function (j) { return (index = j); });
  }
  function snippet(text, word) {
    var i = text.toLowerCase().indexOf(word);
    if (i < 0) return text.slice(0, 90);
    return (i > 30 ? '…' : '') + text.slice(Math.max(0, i - 30), i + 70) + '…';
  }
  function closeHits() {
    hits.hidden = true;
    hits.replaceChildren();
    sel = -1;
  }
  function mark() {
    Array.prototype.forEach.call(hits.children, function (li, i) { li.classList.toggle('active', i === sel); });
  }
  function move(step) {
    var n = hits.children.length;
    if (!n) return;
    sel = (sel + step + n) % n;
    mark();
  }
  if (q && hits) {
    q.addEventListener('input', function () {
      clearTimeout(timer);
      timer = setTimeout(function () {
        var words = q.value.trim().toLowerCase().split(/\s+/).filter(Boolean);
        if (!words.length) return closeHits();
        load().then(function (idx) {
          var res = [];
          idx.forEach(function (p) {
            var t = p.title.toLowerCase(), x = p.text.toLowerCase(), score = 0;
            for (var i = 0; i < words.length; i++) {
              if (t.indexOf(words[i]) >= 0) score += 5;
              else if (x.indexOf(words[i]) >= 0) score += 1;
              else return;
            }
            res.push({ p: p, s: score });
          });
          res.sort(function (a, b) { return b.s - a.s; });
          hits.replaceChildren();
          sel = -1;
          if (!res.length) {
            var none = document.createElement('li');
            none.textContent = 'Nothing found.';
            hits.appendChild(none);
          }
          res.slice(0, 6).forEach(function (r) {
            var li = document.createElement('li'), a = document.createElement('a'), s = document.createElement('span');
            a.href = r.p.url;
            a.textContent = r.p.title;
            s.textContent = snippet(r.p.text, words[0]);
            li.append(a, s);
            hits.appendChild(li);
          });
          hits.hidden = false;
        }).catch(function () { closeHits(); });
      }, 120);
    });
    document.addEventListener('keydown', function (e) {
      var tag = document.activeElement ? document.activeElement.tagName : '';
      if (e.key === '/' && document.activeElement !== q && tag !== 'INPUT' && tag !== 'TEXTAREA') {
        e.preventDefault();
        q.focus();
      }
      if (e.key === 'Escape') {
        closeHits();
        if (document.activeElement === q) q.blur();
      }
      if (hits.hidden) return;
      if (e.key === 'ArrowDown') { e.preventDefault(); move(1); }
      else if (e.key === 'ArrowUp') { e.preventDefault(); move(-1); }
      else if (e.key === 'Enter' && sel >= 0) {
        var a = hits.children[sel] && hits.children[sel].querySelector('a');
        if (a) { e.preventDefault(); window.location.href = a.href; }
      }
    });
    document.addEventListener('click', function (e) {
      if (!e.target || !e.target.closest || !e.target.closest('.search')) closeHits();
    });
  }

  /* ── Heading anchors + table of contents ─────────────────────────────── */
  var article = document.querySelector('.doc article');
  if (article) {
    var toc = document.getElementById('toc-list');
    var heads = Array.prototype.slice.call(article.querySelectorAll('h2, h3'));
    var used = {};
    heads.forEach(function (h) {
      var title = h.textContent.trim();
      var id = h.id;
      if (!id) {
        var base = title.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'section';
        id = base;
        var n = 2;
        while (used[id] || document.getElementById(id)) { id = base + '-' + n++; }
      }
      used[id] = 1;
      h.id = id;

      var anchor = document.createElement('a');
      anchor.className = 'anchor';
      anchor.href = '#' + id;
      anchor.textContent = '#';
      anchor.setAttribute('aria-label', 'Link to ' + title);
      h.appendChild(anchor);

      if (toc) {
        var li = document.createElement('li'), link = document.createElement('a');
        link.href = '#' + id;
        link.textContent = title;
        if (h.tagName === 'H3') link.className = 'sub';
        li.appendChild(link);
        toc.appendChild(li);
      }
    });
    if (toc && heads.length) {
      var links = Array.prototype.slice.call(toc.querySelectorAll('a'));
      function syncActive() {
        var pos = window.scrollY + 130, cur = -1;
        heads.forEach(function (h, i) {
          if (h.getBoundingClientRect().top + window.scrollY <= pos) cur = i;
        });
        links.forEach(function (a, i) { a.classList.toggle('active', i === cur); });
      }
      window.addEventListener('scroll', syncActive, { passive: true });
      syncActive();
    }
  }
})();
