/* Vaago · animações da home: GSAP (hero, parallax, progresso) + Framer Motion (reveals, hover, FAQ). */
(function () {
  var root = document.documentElement;
  var reduce = matchMedia("(prefers-reduced-motion: reduce)").matches;
  var G = window.gsap, M = window.Motion;
  if (reduce || !G || !M) { root.classList.remove("js"); return; }
  window.__vaagoMotion = true;
  if (window.ScrollTrigger) G.registerPlugin(window.ScrollTrigger);
  var ease = [0.16, 1, 0.3, 1];

  /* GSAP: entrada do hero, um único momento orquestrado */
  var tl = G.timeline({ paused: true, defaults: { ease: "expo.out" } });
  tl.fromTo(".hero-copy h1", { y: 56, opacity: 0 }, { y: 0, opacity: 1, duration: 1.5 }, 0.05)
    .fromTo(".hero-copy p", { y: 30, opacity: 0 }, { y: 0, opacity: 1, duration: 1.2 }, 0.3)
    .fromTo(".hero-actions > *", { y: 26, opacity: 0 }, { y: 0, opacity: 1, duration: 1.1, stagger: 0.12 }, 0.55)
    .fromTo(".hero-art", { opacity: 0, x: 60 }, { opacity: 1, x: 0, duration: 1.7 }, 0.1)
    .fromTo(".hero-art .bg", { scale: 1.12 }, { scale: 1, duration: 2.4, ease: "power3.out" }, 0.1)
    .fromTo(".hero-art .m1", { y: 80, opacity: 0 }, { y: 0, opacity: 1, duration: 1.6 }, 0.6);

  if (window.ScrollTrigger) {
    var bar = document.createElement("div");
    bar.className = "progress"; bar.setAttribute("aria-hidden", "true");
    document.body.appendChild(bar);
    G.fromTo(bar, { scaleX: 0 }, { scaleX: 1, ease: "none", scrollTrigger: { start: 0, end: "max", scrub: 0.3 } });

    tl.eventCallback("onComplete", function () {
      G.to(".hero-art .bg", { yPercent: 6, ease: "none", scrollTrigger: { trigger: ".hero", start: "top top", end: "bottom top", scrub: true } });
      G.to(".hero-art .m1", { yPercent: -6, ease: "none", scrollTrigger: { trigger: ".hero", start: "top top", end: "bottom top", scrub: true } });
    });
  }


  /* Scroll suave com inércia (rato/trackpad). No toque mantém-se o scroll nativo. */
  var fine = matchMedia("(hover: hover) and (pointer: fine)").matches;
  if (fine) {
    var cur = scrollY, tgt = scrollY, lastWheel = 0, running = false, last = 0;
    var max = function () { return document.documentElement.scrollHeight - innerHeight; };
    var clamp = function (v) { return Math.max(0, Math.min(max(), v)); };
    root.style.scrollBehavior = "auto";
    var tick = function () {
      var now = performance.now(), dt = Math.min(64, now - (last || now - 16.7)); last = now;
      var k = 1 - Math.pow(1 - 0.08, dt / 16.667);
      cur += (tgt - cur) * k;
      if (Math.abs(tgt - cur) < 0.4) { cur = tgt; G.ticker.remove(tick); running = false; last = 0; }
      window.scrollTo(0, cur);
    };
    var go = function () { if (!running) { running = true; last = 0; G.ticker.add(tick); } };
    addEventListener("wheel", function (e) {
      if (e.ctrlKey || e.defaultPrevented) return;
      var el = e.target.closest && e.target.closest("[data-native-scroll]");
      if (el) return;
      e.preventDefault();
      lastWheel = performance.now();
      var d = e.deltaMode === 1 ? e.deltaY * 18 : e.deltaMode === 2 ? e.deltaY * innerHeight : e.deltaY;
      if (!running) { cur = scrollY; tgt = scrollY; }
      tgt = clamp(tgt + d * 0.85);
      go();
    }, { passive: false });
    addEventListener("scroll", function () {
      if (!running && Math.abs(scrollY - cur) > 1) { cur = tgt = scrollY; }
    }, { passive: true });
    addEventListener("resize", function () { tgt = clamp(tgt); });
    var glide = function (y) { if (!running) cur = scrollY; tgt = clamp(y); go(); };
    document.addEventListener("click", function (e) {
      var a = e.target.closest && e.target.closest('a[href^="#"]');
      if (!a || e.defaultPrevented || e.metaKey || e.ctrlKey || e.shiftKey) return;
      var id = a.getAttribute("href").slice(1), el = id ? document.getElementById(id) : document.body;
      if (!el) return;
      e.preventDefault();
      glide(id ? el.getBoundingClientRect().top + scrollY - 70 : 0);
      history.replaceState(null, "", id ? "#" + id : location.pathname);
    });
    addEventListener("keydown", function (e) {
      if (document.activeElement && document.activeElement !== document.body) return;
      var map = { ArrowDown: 90, ArrowUp: -90, PageDown: innerHeight * 0.85, PageUp: -innerHeight * 0.85 };
      if (e.key in map) { e.preventDefault(); glide((running ? tgt : scrollY) + map[e.key]); }
      else if (e.key === "Home") { e.preventDefault(); glide(0); }
      else if (e.key === "End") { e.preventDefault(); glide(max()); }
    });
  }

  /* Framer Motion: reveals ao entrar no ecrã */
  var seen = new WeakSet();
  function reveal(el, delay) {
    if (seen.has(el)) return; seen.add(el);
    M.animate(el, { opacity: [0, 1], transform: ["translateY(20px)", "translateY(0px)"] }, { duration: 1, delay: delay || 0, ease: [0.22, 1, 0.36, 1] });
  }
  [".benefits > div", ".noinstall .ni-copy", ".noinstall .ni-steps li", ".product h2", ".product-card", ".features h2", ".feat-grid li", ".barber-copy > *", ".how h2", ".steps article", ".pricing h2", ".pricing .lead", ".includes", ".founders-in", ".faq h2", ".faq details", ".final-cta"].forEach(function (sel) {
    Array.prototype.forEach.call(document.querySelectorAll(sel), function (el, i) {
      M.inView(el, function () { reveal(el, Math.min(i % 3, 2) * 0.07); }, { margin: "0px 0px 14% 0px" });
    });
  });

  /* Framer Motion: microinterações */
  document.querySelectorAll(".product-card").forEach(function (c) {
    c.addEventListener("pointerenter", function () { M.animate(c, { y: -6 }, { duration: 0.35, ease: ease }); });
    c.addEventListener("pointerleave", function () { M.animate(c, { y: 0 }, { duration: 0.5, ease: ease }); });
  });
  document.querySelectorAll(".button, .arrow").forEach(function (b) {
    b.addEventListener("pointerdown", function () { M.animate(b, { scale: 0.96 }, { duration: 0.12 }); });
    ["pointerup", "pointerleave"].forEach(function (ev) {
      b.addEventListener(ev, function () { M.animate(b, { scale: 1 }, { type: "spring", stiffness: 500, damping: 22 }); });
    });
  });
  document.querySelectorAll(".faq details").forEach(function (d) {
    d.addEventListener("toggle", function () {
      var p = d.querySelector("p");
      if (d.open && p) M.animate(p, { opacity: [0, 1], transform: ["translateY(-8px)", "translateY(0px)"] }, { duration: 0.6, ease: ease });
    });
  });

  Array.prototype.forEach.call(document.images, function (im) { if (im.decode) im.decode().catch(function () {}); });

  /* Preloader: sai quando a página carregou; depois arranca o hero */
  var pl = document.querySelector(".pl"), started = performance.now(), again = false;
  try { again = sessionStorage.getItem("vaago:splash") === "1"; sessionStorage.setItem("vaago:splash", "1"); } catch (e) {}
  function leave() {
    window.__vaagoReady = true;
    if (!pl) { tl.play(); return; }
    G.to(pl, { opacity: 0, duration: 0.6, ease: "power2.inOut", onComplete: function () { pl.remove(); } });
    tl.play(0.12);
  }
  function ready() { setTimeout(leave, Math.max(0, (again ? 150 : 900) - (performance.now() - started))); }
  if (document.readyState === "complete") ready(); else addEventListener("load", ready, { once: true });
})();
