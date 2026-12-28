(function () {
  // Cells without a number (an unplayed game's score) sort below 0.
  function num(s) { var n = parseFloat(s); return isNaN(n) ? -1 : n; }

  // sorted, if given, is {col, ascending}: the order to restore after a live update.
  function makeSortable(table, sorted) {
    var ths = Array.from(table.querySelectorAll('tr:first-child th'));
    if (!ths.length) return;
    ths.forEach(function (th) { th._label = th.textContent.trim(); });

    function sort(col, ascending) {
      var th = ths[col];
      var isNum = th.dataset.sort === 'number';
      var rows = Array.from(table.rows).slice(1);
      rows.sort(function (a, b) {
        var av = a.cells[col] ? a.cells[col].textContent.trim() : '';
        var bv = b.cells[col] ? b.cells[col].textContent.trim() : '';
        if (isNum) return num(av) - num(bv);
        return av.localeCompare(bv, undefined, {sensitivity: 'base'});
      });
      if (!ascending) rows.reverse();
      rows.forEach(function (r) { r.parentNode.appendChild(r); });
      ths.forEach(function (h) { h.textContent = h._label; });
      th.textContent = th._label + (ascending ? ' ↑' : ' ↓');
      table._sorted = {col: col, ascending: ascending};
    }

    ths.forEach(function (th) {
      th.style.cursor = 'pointer';
      th.addEventListener('click', function () {
        var was = table._sorted;
        sort(th.cellIndex, !(was && was.col === th.cellIndex && was.ascending));
      });
    });
    if (sorted && ths[sorted.col]) sort(sorted.col, sorted.ascending);
  }

  // Live pages: each [data-live] block names a URL whose text changes when its games do.
  // When it changes, the page is fetched again and only those blocks are replaced.
  var every = 60000;

  function text(url) {
    return fetch(url, {cache: 'no-store'}).then(function (r) {
      if (!r.ok || r.redirected) throw new Error(r.status);
      return r.text();
    });
  }

  function swap(el, fresh) {
    if (!fresh || el.contains(document.activeElement)) return; // someone is using it; try next time
    var tables = Array.from(el.querySelectorAll('table.tw-sortable'));
    var scrolled = Array.from(el.querySelectorAll('table, .bracket')).map(function (x) { return x.scrollLeft; });
    el.innerHTML = fresh.innerHTML;
    el.dataset.version = fresh.dataset.version;
    el.querySelectorAll('table.tw-sortable').forEach(function (t, i) { makeSortable(t, tables[i] && tables[i]._sorted); });
    el.querySelectorAll('table, .bracket').forEach(function (x, i) { x.scrollLeft = scrolled[i] || 0; });
  }

  function startLive() {
    var els = Array.from(document.querySelectorAll('[data-live]'));
    if (!els.length || !window.fetch) return;
    var last = Date.now(), busy = false;

    function note(s) {
      document.querySelectorAll('[data-live-note]').forEach(function (n) { n.textContent = s; });
    }
    function check() {
      if (document.hidden || busy) return;
      busy = true;
      last = Date.now();
      var urls = els.map(function (e) { return e.dataset.live; }).filter(function (u, i, a) { return a.indexOf(u) === i; });
      Promise.all(urls.map(text)).then(function (versions) {
        var stale = els.filter(function (e) { return versions[urls.indexOf(e.dataset.live)] !== e.dataset.version; });
        if (!stale.length) return;
        return text(location.href).then(function (html) {
          var doc = new DOMParser().parseFromString(html, 'text/html');
          stale.forEach(function (e) { swap(e, doc.getElementById(e.id)); });
        });
      }).then(function () {
        note('Scores update automatically. Last checked ' + new Date().toLocaleTimeString([], {hour: 'numeric', minute: '2-digit'}) + '.');
      }, function () {
        note('Could not check for new scores. Trying again in a minute.');
      }).then(function () { busy = false; });
    }

    note('Scores update automatically.');
    setInterval(check, every);
    document.addEventListener('visibilitychange', function () {
      if (Date.now() - last > every / 4) check();
    });
  }

  document.addEventListener('DOMContentLoaded', function () {
    document.querySelectorAll('table.tw-sortable').forEach(function (t) { makeSortable(t); });
    startLive();
  });
}());
