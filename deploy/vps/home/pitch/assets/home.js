/* Animações da home: GSAP (hero e scroll) + Framer Motion/DOM (reveals e microinterações). */
(function () {
  var root = document.documentElement;
  var reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  var G = window.gsap, M = window.Motion;
  if (reduce || !G || !M) { root.classList.remove("js"); return; }

  if (window.ScrollTrigger) G.registerPlugin(window.ScrollTrigger);
  var ease = [0.16, 1, 0.3, 1];

  /* ── GSAP: entrada do hero (um único momento orquestrado) ── */
  var tl = G.timeline({ paused: true, defaults: { ease: "power4.out" } });
  tl.fromTo(".hero h1", { y: 46, opacity: 0 }, { y: 0, opacity: 1, duration: 1.0 }, 0.05)
    .fromTo(".hero .lead", { y: 26, opacity: 0 }, { y: 0, opacity: 1, duration: 0.8 }, 0.25)
    .fromTo(".hero .cta-row .btn", { y: 22, opacity: 0 }, { y: 0, opacity: 1, duration: 0.7, stagger: 0.08 }, 0.4)
    .fromTo(".hero .cta-note", { opacity: 0 }, { opacity: 1, duration: 0.7 }, 0.7)
    .fromTo(".hero .phone.a", { y: 90, opacity: 0 }, { y: 0, opacity: 1, duration: 1.2 }, 0.15)
    .fromTo(".hero .phone.b", { y: 120, opacity: 0 }, { y: 0, opacity: 1, duration: 1.2 }, 0.32);

  /* ── GSAP + ScrollTrigger: profundidade e progresso ── */
  if (window.ScrollTrigger) {
    var bar = document.createElement("div");
    bar.className = "progress";
    bar.setAttribute("aria-hidden", "true");
    document.body.appendChild(bar);
    G.fromTo(bar, { scaleX: 0 }, { scaleX: 1, ease: "none", scrollTrigger: { start: 0, end: "max", scrub: 0.3 } });

    tl.eventCallback("onComplete", function () {
      G.to(".hero .phone.a", { yPercent: -7, ease: "none", scrollTrigger: { trigger: ".hero", start: "top top", end: "bottom top", scrub: 0.6 } });
      G.to(".hero .phone.b", { yPercent: 5, ease: "none", scrollTrigger: { trigger: ".hero", start: "top top", end: "bottom top", scrub: 0.6 } });
    });

    G.utils.toArray(".pvis").forEach(function (box) {
      var phones = box.querySelectorAll(".phone, .browser");
      phones.forEach(function (el, i) {
        G.fromTo(el, { yPercent: i % 2 ? 6 : -2 }, { yPercent: i % 2 ? -3 : 3, ease: "none", scrollTrigger: { trigger: box, start: "top bottom", end: "bottom top", scrub: 0.8 } });
      });
    });

    G.utils.toArray("tbody tr").forEach(function (row) {
      G.from(row, { opacity: 0, x: -18, duration: 0.6, ease: "power3.out", scrollTrigger: { trigger: row, start: "top 92%", once: true } });
    });
  }

  /* ── Framer Motion: reveals ao entrar no ecrã ── */
  var seen = new WeakSet();
  function reveal(el, delay) {
    if (seen.has(el)) return;
    seen.add(el);
    M.animate(el, { opacity: [0, 1], transform: ["translateY(28px)", "translateY(0px)"] }, { duration: 0.75, delay: delay || 0, ease: ease });
  }
  var groups = [
    "section h2", "section .sub", ".fine", ".note", ".table-wrap",
    ".problem-grid .pt", ".positions .pt", ".goal li", ".prow", ".step", ".col", ".acard", ".demo"
  ];
  groups.forEach(function (sel) {
    var els = Array.prototype.slice.call(document.querySelectorAll(sel));
    els.forEach(function (el, i) {
      M.inView(el, function () { reveal(el, Math.min(i, 3) * 0.09); }, { margin: "0px 0px -10% 0px" });
    });
  });

  /* ── Framer Motion: microinterações ── */
  document.querySelectorAll(".acard, .prow").forEach(function (card) {
    card.addEventListener("pointerenter", function () { M.animate(card, { y: -6 }, { duration: 0.35, ease: ease }); });
    card.addEventListener("pointerleave", function () { M.animate(card, { y: 0 }, { duration: 0.5, ease: ease }); });
  });
  document.querySelectorAll(".btn").forEach(function (btn) {
    btn.addEventListener("pointerdown", function () { M.animate(btn, { scale: 0.96 }, { duration: 0.12 }); });
    ["pointerup", "pointerleave"].forEach(function (ev) {
      btn.addEventListener(ev, function () { M.animate(btn, { scale: 1 }, { type: "spring", stiffness: 500, damping: 22 }); });
    });
  });

  /* ── Preloader: sai quando a página carregou (mín. 0,9 s, uma vez por sessão); depois arranca o hero. ── */
  var pl = document.querySelector(".pl");
  var started = performance.now(), seenPl = false;
  try { seenPl = sessionStorage.getItem("vaago:home-splash") === "1"; sessionStorage.setItem("vaago:home-splash", "1"); } catch (e) {}
  function leave() {
    window.__vaagoReady = true;
    if (!pl) { tl.play(); return; }
    G.to(pl, { opacity: 0, scale: 1.04, duration: 0.55, ease: "power3.inOut", onComplete: function () { pl.remove(); } });
    tl.play(0.12);
  }
  function whenReady() { window.setTimeout(leave, Math.max(0, (seenPl ? 150 : 900) - (performance.now() - started))); }
  if (document.readyState === "complete") whenReady(); else window.addEventListener("load", whenReady, { once: true });

  /* Segurança: se algo falhar, nada fica escondido. */
  window.setTimeout(function () { if (!window.__vaagoReady) { root.classList.remove("js"); if (pl) pl.remove(); } }, 6000);
})();
