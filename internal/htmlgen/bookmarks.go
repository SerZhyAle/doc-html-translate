package htmlgen

import (
	"encoding/json"
	"fmt"
	"strings"

	"doc-html-translate/internal/i18n"
)

const bookmarksCSS = `<style id="dht-bookmarks-css">
.dht-bookmarks-panel{position:fixed;z-index:10001;inset-block-start:3.5em;inset-inline-end:1em;width:min(30em,calc(100vw - 2em));max-height:75vh;overflow:auto;box-sizing:border-box;padding:1em;background:var(--dht-bar-bg);color:var(--dht-bar-fg);border:1px solid var(--dht-border);box-shadow:0 8px 24px #0005;font:var(--dht-fs,14px)/1.4 "Segoe UI",system-ui,sans-serif}
.dht-navbar .dht-bookmarks-panel{position:absolute;inset-block-start:calc(100% + 1px + var(--dht-gap) / 2);width:min(30em,calc(100% - 2em))}
.dht-bookmarks-panel[hidden]{display:none}
.dht-bookmarks-panel:not([hidden]){display:flex;flex-direction:column;gap:var(--dht-gap)}
.dht-bm-head{display:flex;align-items:center;justify-content:space-between;gap:var(--dht-gap)}
.dht-bm-add{display:flex;flex-wrap:wrap;align-items:stretch;gap:var(--dht-gap)}
.dht-bm-add[hidden]{display:none}
.dht-bookmarks-panel input[type="text"]{flex:1 1 12em;min-width:0;box-sizing:border-box;min-height:var(--dht-tgt);padding:0 var(--dht-gap);background:var(--dht-bg);color:var(--dht-fg);border:1px solid var(--dht-border);border-radius:var(--dht-radius);font:inherit}
.dht-bookmarks-panel .dht-bm-btn{display:inline-flex;align-items:center;justify-content:center;gap:var(--dht-gap);box-sizing:border-box;min-width:var(--dht-tgt);min-height:var(--dht-tgt);max-width:100%;padding:calc(4px * var(--dht-s)) var(--dht-pad);background:transparent;color:var(--dht-bar-fg);border:1px solid var(--dht-border);border-radius:var(--dht-radius);font:inherit;font-size:var(--dht-fs);line-height:1.35;text-align:center;cursor:pointer}
.dht-bookmarks-panel .dht-bm-btn:hover{border-color:var(--dht-accent);background:rgba(127,127,127,0.14)}
.dht-bookmarks-panel .dht-bm-primary{background:var(--dht-accent);color:var(--dht-bg);border-color:var(--dht-accent);font-weight:600}
.dht-bookmarks-panel .dht-bm-primary:hover{background:var(--dht-accent);filter:brightness(1.08)}
.dht-bm-status{margin:0;font-size:var(--dht-fs-note);color:var(--dht-muted)}
.dht-bm-status:empty{display:none}
.dht-bm-notice{display:flex;flex-direction:column;gap:var(--dht-gap);padding:var(--dht-gap);border:1px solid var(--dht-border);border-inline-start:calc(3px * var(--dht-s)) solid var(--dht-accent);border-radius:var(--dht-radius);background:var(--dht-bg);color:var(--dht-fg)}
.dht-bm-notice[hidden]{display:none}
.dht-bm-notice-actions{display:flex;flex-wrap:wrap;align-items:stretch;gap:var(--dht-gap)}
.dht-bm-empty{margin:0;color:var(--dht-muted)}
.dht-bm-empty[hidden]{display:none}
.dht-bm-list{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:var(--dht-gap)}
.dht-bm-item{display:flex;flex-wrap:wrap;align-items:stretch;gap:var(--dht-gap);padding-bottom:var(--dht-gap);border-bottom:1px solid var(--dht-border)}
.dht-bm-item:last-child{padding-bottom:0;border-bottom:0}
.dht-bm-jump{flex:1 1 11em;min-width:0;display:flex;flex-direction:column;align-items:flex-start;justify-content:center;gap:2px;box-sizing:border-box;min-height:var(--dht-tgt);padding:calc(4px * var(--dht-s)) var(--dht-gap);background:transparent;color:var(--dht-link);border:1px solid transparent;border-radius:var(--dht-radius);text-align:start;font:inherit;cursor:pointer;overflow-wrap:anywhere}
.dht-bm-jump:hover{border-color:var(--dht-accent);background:rgba(127,127,127,0.14)}
.dht-bm-meta{font-size:var(--dht-fs-note);color:var(--dht-muted)}
.dht-bm-actions{display:flex;flex-wrap:wrap;align-items:stretch;gap:var(--dht-gap)}
.dht-bm-edit{display:flex;flex-wrap:wrap;align-items:stretch;gap:var(--dht-gap);flex:1 1 100%}
.dht-bookmarks-panel :focus-visible{outline:2px solid var(--dht-accent);outline-offset:2px}
@media (forced-colors: active){
  .dht-bookmarks-panel .dht-bm-primary{forced-color-adjust:none;background:Highlight;color:HighlightText;border-color:Highlight}
}
@media (prefers-contrast: more){
  .dht-bookmarks-panel .dht-bm-btn,.dht-bookmarks-panel input[type="text"],.dht-bm-notice{border-color:currentColor}
}
</style>`

func bookmarksControlsHTML() string {
	title := htmlEscape(i18n.S("Bookmarks"))
	closeLabel := htmlEscape(i18n.S("Close"))
	addLabel := htmlEscape(i18n.S("Add bookmark"))
	inputLabel := htmlEscape(i18n.S("Bookmark label"))
	emptyLabel := htmlEscape(i18n.S("No bookmarks in this book yet"))
	return fmt.Sprintf(
		`<button id="dht-bookmarks-button" class="dht-btn" type="button" aria-controls="dht-bookmarks-panel" aria-expanded="false" title="%[1]s">%[1]s</button>`+
			`<section id="dht-bookmarks-panel" class="dht-bookmarks-panel" lang="%[6]s"%[7]s aria-label="%[1]s" hidden>`+
			`<div class="dht-bm-head"><strong>%[1]s</strong><button id="dht-bookmarks-close" class="dht-bm-btn" type="button" aria-label="%[2]s">%[2]s</button></div>`+
			`<form id="dht-bookmarks-add-form" class="dht-bm-add">`+
			`<input id="dht-bookmarks-input" type="text" maxlength="140" autocomplete="off" aria-label="%[4]s" placeholder="%[4]s">`+
			`<button id="dht-bookmarks-add" class="dht-bm-btn dht-bm-primary" type="submit">%[3]s</button>`+
			`</form>`+
			`<p id="dht-bookmarks-status" class="dht-bm-status" role="status" aria-live="polite"></p>`+
			`<div id="dht-bookmarks-notice" class="dht-bm-notice" role="status" aria-live="polite" hidden></div>`+
			`<p id="dht-bookmarks-empty" class="dht-bm-empty">%[5]s</p>`+
			`<ol id="dht-bookmarks-list" class="dht-bm-list"></ol>`+
			`</section>`,
		title, closeLabel, addLabel, inputLabel, emptyLabel, i18n.Language(), chromeDirAttr(),
	)
}

func jsJSON(v any) string {
	b, _ := json.Marshal(v)
	return strings.NewReplacer("\u2028", `\u2028`, "\u2029", `\u2029`).Replace(string(b))
}

func bookmarksScript(bmKey, self, indexHref string, idx, total int, pageHrefs []string) string {
	if pageHrefs == nil {
		pageHrefs = []string{}
	}
	words := []string{
		i18n.S("Page {1}"),
		i18n.S("Rename"),
		i18n.S("Save"),
		i18n.S("Cancel"),
		i18n.S("Remove"),
		i18n.S("Bookmark saved"),
		i18n.S("Bookmark renamed"),
		i18n.S("Bookmark removed"),
		i18n.S("Could not save bookmark. Browser storage is full or unavailable."),
		i18n.S("This bookmark's spot moved after re-conversion (saved on page {1})."),
		i18n.S("Go to page {1}"),
		i18n.S("Bookmark label"),
	}
	s := strings.ReplaceAll(bookmarksRuntime, "__BMKEY__", jsString(bmKey))
	s = strings.ReplaceAll(s, "__SELF__", jsString(self))
	s = strings.ReplaceAll(s, "__INDEX__", jsString(indexHref))
	s = strings.ReplaceAll(s, "__IDX__", fmt.Sprintf("%d", idx))
	s = strings.ReplaceAll(s, "__TOTAL__", fmt.Sprintf("%d", total))
	s = strings.ReplaceAll(s, "__PAGES__", jsJSON(pageHrefs))
	s = strings.ReplaceAll(s, "__WORDS__", jsJSON(words))
	return s
}

const bookmarksRuntime = `<script id="dht-bookmarks-script">//<![CDATA[
(function(){
	var BM_KEY = "dht_bookmarks:" + __BMKEY__;
	var SELF = __SELF__;
	var INDEX = __INDEX__;
	var IDX = __IDX__;
	var TOTAL = __TOTAL__;
	var PAGES = __PAGES__;
	var W = __WORDS__;

	var button = document.getElementById("dht-bookmarks-button");
	var panel = document.getElementById("dht-bookmarks-panel");
	var closeBtn = document.getElementById("dht-bookmarks-close");
	var addForm = document.getElementById("dht-bookmarks-add-form");
	var addInput = document.getElementById("dht-bookmarks-input");
	var statusEl = document.getElementById("dht-bookmarks-status");
	var noticeEl = document.getElementById("dht-bookmarks-notice");
	var emptyEl = document.getElementById("dht-bookmarks-empty");
	var listEl = document.getElementById("dht-bookmarks-list");
	if (!button || !panel || !listEl) return;

	var CHROME_SKIP = "script,style,template,noscript,svg,nav,.dht-navbar,.dht-toolbar,.dht-contents,.dht-search-panel,.dht-bookmarks-panel,[hidden],[aria-hidden='true']";
	var editingId = null;

	function fmt(tpl, a){ return String(tpl || "").replace("{1}", String(a)); }
	function isSafeRelHref(h){ return typeof h === "string" && !!h && !/^[a-z][a-z0-9+.-]*:|^[\/\\]/i.test(h); }
	function currentFrac(){
		var h = document.documentElement.scrollHeight - window.innerHeight;
		if (h <= 0) return 0;
		var f = window.scrollY / h;
		return f < 0 ? 0 : (f > 1 ? 1 : f);
	}
	function readingLine(){
		var vh = window.innerHeight > 0 ? window.innerHeight : 0;
		return (window.scrollY || 0) + vh / 3;
	}
	function pageTop(el){
		return el.getBoundingClientRect().top + (window.scrollY || 0);
	}
	function isChromeNode(el){
		return !!(el && el.closest && el.closest(CHROME_SKIP));
	}
	function cleanSnippet(raw, limit){
		var s = String(raw || "").replace(/\s+/g, " ").trim();
		if (!s) return "";
		if (s.length > limit) s = s.slice(0, limit).trim() + "..";
		return s;
	}
	function currentAnchor(){
		var line = readingLine();
		var bestFrag = "";
		var bestOff = 0;
		var nodes = document.querySelectorAll("[id]");
		for (var i = 0; i < nodes.length; i++) {
			var n = nodes[i];
			if (!n.id || isChromeNode(n)) continue;
			if (n.id.indexOf("dht-") === 0) continue;
			var top = pageTop(n);
			if (top <= line) {
				bestFrag = n.id;
				bestOff = Math.max(0, Math.round(line - top));
			} else if (bestFrag) {
				break;
			}
		}
		return { frag: bestFrag, off: bestOff };
	}
	function suggestLabel(){
		var line = readingLine();
		var bestHeading = "";
		var headings = document.querySelectorAll("h1,h2,h3,h4,h5,h6");
		for (var i = 0; i < headings.length; i++) {
			var h = headings[i];
			if (isChromeNode(h)) continue;
			var txt = cleanSnippet(h.textContent, 80);
			if (!txt) continue;
			if (pageTop(h) <= line) bestHeading = txt;
			else if (bestHeading) break;
		}
		if (bestHeading) return bestHeading;
		var blocks = document.querySelectorAll("p,li,blockquote,figcaption");
		for (var j = 0; j < blocks.length; j++) {
			var b = blocks[j];
			if (isChromeNode(b)) continue;
			var rect = b.getBoundingClientRect();
			if (rect.bottom < 0) continue;
			var snip = cleanSnippet(b.textContent, 60);
			if (snip) return snip;
		}
		return fmt(W[0], IDX > 0 ? IDX : 1);
	}
	function sortBookmarks(items){
		return items.slice().sort(function(a, b){
			var pa = (a.page || 1), pb = (b.page || 1);
			if (pa !== pb) return pa - pb;
			var fa = typeof a.frac === "number" ? a.frac : 0;
			var fb = typeof b.frac === "number" ? b.frac : 0;
			if (fa !== fb) return fa - fb;
			return (a.createdAt || 0) - (b.createdAt || 0);
		});
	}
	function readBookmarks(){
		try {
			var raw = localStorage.getItem(BM_KEY);
			if (!raw) return [];
			var parsed = JSON.parse(raw);
			if (!Array.isArray(parsed)) return [];
			return sortBookmarks(parsed.filter(function(item){
				return item && typeof item === "object" && typeof item.id === "string" && item.id;
			}));
		} catch (e) {
			return [];
		}
	}
	function writeBookmarks(items){
		try {
			localStorage.setItem(BM_KEY, JSON.stringify(sortBookmarks(items)));
			return true;
		} catch (e) {
			setStatus(W[8]);
			return false;
		}
	}
	function setStatus(msg){
		if (statusEl) statusEl.textContent = msg || "";
	}
	function clearNotice(){
		if (!noticeEl) return;
		noticeEl.hidden = true;
		noticeEl.replaceChildren();
	}
	function nearestPage(bm){
		var maxP = TOTAL > 0 ? TOTAL : (PAGES.length || 1);
		var savedPage = bm.page > 0 ? bm.page : 1;
		var savedTotal = bm.total > 0 ? bm.total : 0;
		if (savedTotal > 1 && maxP > 1 && savedTotal !== maxP && savedPage <= savedTotal) {
			var mapped = Math.round(((savedPage - 1) / (savedTotal - 1)) * (maxP - 1)) + 1;
			return Math.min(maxP, Math.max(1, mapped));
		}
		return Math.min(maxP, Math.max(1, savedPage));
	}
	function pageURL(href, bmId, frag){
		var base = INDEX ? new URL(INDEX, location.href) : new URL(location.href);
		var url = new URL(href, base);
		if (document.documentElement.classList.contains("dht-fitw")) url.searchParams.set("w", "1");
		if (bmId) {
			url.searchParams.set("dhtbm", bmId);
			url.hash = frag ? encodeURIComponent(frag) : "dht-bm";
		}
		return url.href;
	}
	function scrollToBookmarkHere(bm){
		if (bm.frag) {
			var el = document.getElementById(bm.frag);
			if (el) {
				var vh = window.innerHeight > 0 ? window.innerHeight : 0;
				var y = Math.max(0, pageTop(el) + (bm.off || 0) - vh / 3);
				window.scrollTo(0, y);
				return true;
			}
			return false;
		}
		var h = document.documentElement.scrollHeight - window.innerHeight;
		var f = typeof bm.frac === "number" ? bm.frac : 0;
		window.scrollTo(0, h > 0 ? Math.round(f * h) : 0);
		return true;
	}
	function showRecovery(bm){
		if (!noticeEl) return;
		noticeEl.replaceChildren();
		var msg = document.createElement("span");
		msg.textContent = fmt(W[9], bm.page > 0 ? bm.page : 1);
		var actions = document.createElement("div");
		actions.className = "dht-bm-notice-actions";
		var near = nearestPage(bm);
		var goBtn = document.createElement("button");
		goBtn.type = "button";
		goBtn.className = "dht-bm-btn dht-bm-primary";
		goBtn.textContent = fmt(W[10], near);
		goBtn.addEventListener("click", function(){
			clearNotice();
			var targetHref = (PAGES.length >= near && PAGES[near - 1]) ? PAGES[near - 1] : SELF;
			if (targetHref && targetHref === SELF) {
				var h = document.documentElement.scrollHeight - window.innerHeight;
				var f = typeof bm.frac === "number" ? bm.frac : 0;
				window.scrollTo(0, h > 0 ? Math.round(f * h) : 0);
				setOpen(false, false);
			} else if (isSafeRelHref(targetHref)) {
				location.href = pageURL(targetHref, "", "");
			}
		});
		var rmBtn = document.createElement("button");
		rmBtn.type = "button";
		rmBtn.className = "dht-bm-btn";
		rmBtn.textContent = W[4];
		rmBtn.addEventListener("click", function(){
			removeBookmark(bm.id);
			clearNotice();
		});
		actions.append(goBtn, rmBtn);
		noticeEl.append(msg, actions);
		noticeEl.hidden = false;
		goBtn.focus();
	}
	function jumpTo(bm){
		clearNotice();
		var sameTotal = !(bm.total > 0 && TOTAL > 0 && bm.total !== TOTAL);
		var pageInRange = !(TOTAL > 0 && bm.page > TOTAL);
		var hrefKnown = !PAGES.length || (bm.href && PAGES.indexOf(bm.href) >= 0);

		if (SELF && bm.href === SELF) {
			if (pageInRange && bm.frag && document.getElementById(bm.frag)) {
				scrollToBookmarkHere(bm);
				setOpen(false, false);
				return;
			}
			if (sameTotal && pageInRange && !bm.frag) {
				scrollToBookmarkHere(bm);
				setOpen(false, false);
				return;
			}
			showRecovery(bm);
			return;
		}
		if (sameTotal && pageInRange && hrefKnown && isSafeRelHref(bm.href)) {
			location.href = pageURL(bm.href, bm.id, bm.frag || "");
			return;
		}
		showRecovery(bm);
	}
	function removeBookmark(id){
		var items = readBookmarks();
		var next = items.filter(function(item){ return item.id !== id; });
		if (!writeBookmarks(next)) return;
		if (editingId === id) editingId = null;
		setStatus(W[7]);
		render();
	}
	function saveRename(id, rawLabel){
		var label = cleanSnippet(rawLabel, 140);
		if (!label) return;
		var items = readBookmarks();
		var changed = false;
		for (var i = 0; i < items.length; i++) {
			if (items[i].id === id) {
				items[i].label = label;
				changed = true;
				break;
			}
		}
		if (!changed) return;
		if (!writeBookmarks(items)) return;
		editingId = null;
		setStatus(W[6]);
		render();
	}
	function render(){
		var items = readBookmarks();
		listEl.replaceChildren();
		if (emptyEl) emptyEl.hidden = items.length > 0;
		for (var i = 0; i < items.length; i++) {
			(function(bm){
				var li = document.createElement("li");
				li.className = "dht-bm-item";
				if (editingId === bm.id) {
					var form = document.createElement("form");
					form.className = "dht-bm-edit";
					var inp = document.createElement("input");
					inp.type = "text";
					inp.maxLength = 140;
					inp.value = bm.label || fmt(W[0], bm.page || 1);
					inp.setAttribute("aria-label", W[11]);
					var saveBtn = document.createElement("button");
					saveBtn.type = "submit";
					saveBtn.className = "dht-bm-btn dht-bm-primary";
					saveBtn.textContent = W[2];
					var cancelBtn = document.createElement("button");
					cancelBtn.type = "button";
					cancelBtn.className = "dht-bm-btn";
					cancelBtn.textContent = W[3];
					cancelBtn.addEventListener("click", function(){
						editingId = null;
						render();
					});
					form.addEventListener("submit", function(e){
						e.preventDefault();
						saveRename(bm.id, inp.value);
					});
					inp.addEventListener("keydown", function(e){
						if (e.key === "Escape") {
							e.stopPropagation();
							editingId = null;
							render();
						}
					});
					form.append(inp, saveBtn, cancelBtn);
					li.append(form);
					listEl.append(li);
					inp.focus();
					if (typeof inp.select === "function") inp.select();
					return;
				}
				var jumpBtn = document.createElement("button");
				jumpBtn.type = "button";
				jumpBtn.className = "dht-bm-jump";
				var lbl = document.createElement("span");
				lbl.textContent = bm.label || fmt(W[0], bm.page || 1);
				var meta = document.createElement("span");
				meta.className = "dht-bm-meta";
				meta.textContent = fmt(W[0], bm.page > 0 ? bm.page : 1);
				jumpBtn.append(lbl, meta);
				jumpBtn.addEventListener("click", function(){ jumpTo(bm); });

				var actions = document.createElement("div");
				actions.className = "dht-bm-actions";
				var renameBtn = document.createElement("button");
				renameBtn.type = "button";
				renameBtn.className = "dht-bm-btn";
				renameBtn.textContent = W[1];
				renameBtn.addEventListener("click", function(){
					editingId = bm.id;
					clearNotice();
					render();
				});
				var removeBtn = document.createElement("button");
				removeBtn.type = "button";
				removeBtn.className = "dht-bm-btn";
				removeBtn.textContent = W[4];
				removeBtn.addEventListener("click", function(){ removeBookmark(bm.id); });
				actions.append(renameBtn, removeBtn);
				li.append(jumpBtn, actions);
				listEl.append(li);
			})(items[i]);
		}
	}
	function setOpen(open, focus){
		panel.hidden = !open;
		button.setAttribute("aria-expanded", open ? "true" : "false");
		if (open) {
			editingId = null;
			clearNotice();
			setStatus("");
			if (addForm) {
				addForm.hidden = !SELF;
				if (SELF && addInput) addInput.value = suggestLabel();
			}
			render();
			if (focus) {
				if (SELF && addInput) addInput.focus();
				else if (closeBtn) closeBtn.focus();
			}
		} else if (focus) {
			button.focus();
		}
	}

	if (addForm) {
		addForm.hidden = !SELF;
		addForm.addEventListener("submit", function(e){
			e.preventDefault();
			if (!SELF) return;
			clearNotice();
			var label = cleanSnippet(addInput ? addInput.value : "", 140) || suggestLabel();
			var anchor = currentAnchor();
			var entry = {
				id: "bm_" + Date.now() + "_" + Math.floor(Math.random() * 100000),
				label: label,
				href: SELF,
				page: IDX > 0 ? IDX : 1,
				total: TOTAL > 0 ? TOTAL : 1,
				frag: anchor.frag,
				off: anchor.off,
				frac: currentFrac(),
				createdAt: Date.now()
			};
			var items = readBookmarks();
			items.push(entry);
			if (!writeBookmarks(items)) return;
			setStatus(W[5]);
			if (addInput) addInput.value = suggestLabel();
			render();
		});
	}
	button.addEventListener("click", function(){ setOpen(panel.hidden, true); });
	if (closeBtn) closeBtn.addEventListener("click", function(){ setOpen(false, true); });
	document.addEventListener("keydown", function(e){
		if (e.key === "Escape" && !panel.hidden) {
			if (editingId) { editingId = null; render(); return; }
			setOpen(false, true);
		}
	});
	panel.addEventListener("click", function(e){ e.stopPropagation(); });
	document.addEventListener("click", function(e){
		if (!panel.hidden && e.target && e.target.isConnected && !panel.contains(e.target) && !button.contains(e.target)) {
			setOpen(false, false);
		}
	});

	if (SELF) {
		var params = new URLSearchParams(location.search);
		var targetId = params.get("dhtbm");
		if (targetId) {
			var land = function(){
				var items = readBookmarks();
				var found = null;
				for (var i = 0; i < items.length; i++) {
					if (items[i].id === targetId) { found = items[i]; break; }
				}
				if (!found) return;
				if (!scrollToBookmarkHere(found)) {
					setOpen(true, false);
					showRecovery(found);
				}
				try {
					params.delete("dhtbm");
					var clean = location.pathname + (params.toString() ? "?" + params.toString() : "");
					history.replaceState(null, "", clean);
				} catch (e) {}
			};
			if (document.readyState === "complete") land();
			else window.addEventListener("load", land, { once: true });
		}
	}
})();
//]]></script>`
