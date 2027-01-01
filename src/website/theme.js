// The choice of colours, kept in this browser. Without one, it is as the system.
(() => {
  const root = document.documentElement
  let kept = null
  try { kept = localStorage.getItem("theme") } catch {} // it may be forbidden
  if (kept === "dark" || kept === "light") root.dataset.theme = kept
  document.addEventListener("DOMContentLoaded", () => {
    const button = document.getElementById("theme"), languages = document.getElementById("languages")
    const dark = () => root.dataset.theme ? root.dataset.theme === "dark" : matchMedia("(prefers-color-scheme: dark)").matches
    const say = () => { button.setAttribute("aria-label", dark() ? button.dataset.light : button.dataset.dark); button.title = button.getAttribute("aria-label") }
    button.hidden = false
    say()
    button.addEventListener("click", () => {
      root.dataset.theme = dark() ? "light" : "dark"
      try { localStorage.setItem("theme", root.dataset.theme) } catch {}
      say()
    })
    matchMedia("(prefers-color-scheme: dark)").addEventListener("change", say)
    document.addEventListener("click", e => { if (!languages.contains(e.target)) languages.open = false })
    document.addEventListener("keydown", e => { if (e.key === "Escape") languages.open = false })
  })
})()
