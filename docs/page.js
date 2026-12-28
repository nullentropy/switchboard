(() => {
  "use strict";

  const root = document.documentElement;
  const button = document.querySelector(".mode");
  if (button) {
    const show = () => {
      const dark = root.dataset.theme === "dark";
      button.setAttribute("aria-pressed", String(dark));
      button.setAttribute("aria-label", dark ? "Light theme" : "Dark theme");
    };
    show();
    button.addEventListener("click", () => {
      const dark = root.dataset.theme !== "dark";
      if (dark) root.dataset.theme = "dark";
      else delete root.dataset.theme;
      try { localStorage.setItem("theme", dark ? "dark" : "light"); } catch (e) {}
      show();
    });
  }

  const still = matchMedia("(prefers-reduced-motion: reduce)");
  const videos = [...document.querySelectorAll("video")];
  const seen = new Map();
  const sync = (v) => {
    if (seen.get(v) && !document.hidden && !still.matches) v.play().catch(() => {});
    else v.pause();
  };
  const io = new IntersectionObserver((es) => {
    for (const e of es) {
      seen.set(e.target, e.isIntersecting);
      sync(e.target);
    }
  }, { rootMargin: "200px 0px" });
  for (const v of videos) {
    io.observe(v);
    if (still.matches) v.controls = true;
  }
  document.addEventListener("visibilitychange", () => videos.forEach(sync));
  still.addEventListener("change", () => videos.forEach((v) => { v.controls = still.matches; sync(v); }));
})();
