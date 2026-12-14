// SPDX-License-Identifier: 0BSD
// ECMAScript 2024 (ES2024) with automatic semicolon insertion (ASI).
// Put ; at the start of a statement if it could continue the previous line, e.g. ;[a, b] = pair.
"use strict"

// Restore visibility and expanded ranges only when the saved diff still matches.
function restoreFileState(file) {
  const {node, key} = file
  file.savedOpen = node.open = true
  try {
    const state = JSON.parse(localStorage.getItem(key))
    if (state?.diff === node.dataset.diff && typeof state.closed === "boolean" && Array.isArray(state.expanded)) {
      file.savedOpen = node.open = !state.closed
      return new Set(state.expanded)
    }
    if (state) localStorage.removeItem(key)
  } catch {
    // Storage may be disabled or contain invalid JSON.
  }
  return new Set()
}

// Save non-default choices without storing the file path or diff text.
function saveFileState(file) {
  const {node, key, folds} = file
  file.savedOpen = node.open
  const expanded = folds.filter(row => row.open).map(row => row.range)
  try {
    if (node.open && !expanded.length) localStorage.removeItem(key)
    else localStorage.setItem(key, JSON.stringify({diff: node.dataset.diff, closed: !node.open, expanded}))
  } catch {
    // Keep the controls working when storage is unavailable or full.
  }
}

// Keep the ancestors for navigation and let the browser handle folder disclosure.
function connectFolder(node, files) {
  for (const file of files) file.folders.push(node)
  return {node, files}
}

// Initialize each branch from the restored visibility of its descendants.
function syncFolders(folders) {
  for (const {node, files} of folders) node.open = files.some(file => file.node.open)
}

// Filter the tree without changing the visibility of files in the diff.
function filterFiles(files, folders, query) {
  const needle = query.toLowerCase()
  let count = 0
  for (const {path, link} of files) {
    const visible = path.text.toLowerCase().includes(needle)
    link.parentElement.hidden = !visible
    if (visible) count++
  }
  for (const {node, files} of folders) {
    const visible = files.some(file => !file.link.parentElement.hidden)
    node.parentElement.hidden = !visible
    if (needle && visible) node.open = true
  }
  return count
}

// Clear immediately, including any pending search, and leave the field ready for typing.
function clearSearch(input, update) {
  input.value = ""
  update()
  input.focus()
}

// Reveal the sidebar link and file before measuring either for navigation.
function revealFile(file) {
  file.node.open = true
  for (const folder of file.folders) folder.open = true
}

// Group rows in patch order and link each fold to its original lines, even across chunks.
function groupRows(file, rows, expanded) {
  const chunkIndex = i => Math.floor(i / 64)
  const groups = Map.groupBy(rows, (_, i) => chunkIndex(i))
  file.chunks = Array.from(groups.values(), rows => ({file, rows}))
  let parent
  for (const [index, row] of rows.entries()) {
    row.index = index
    row.chunk = file.chunks[chunkIndex(index)]
    if (row.count) parent = row
    else if (parent && index <= parent.index + parent.count) row.parent = parent
  }

  file.folds = rows.filter(row => row.count)
  for (const [i, fold] of file.folds.entries()) {
    // Subtract preceding previews so saved ranges count only original rows.
    const {index, count} = fold
    fold.range = `${index - i}:${count}`
    fold.open = expanded.has(fold.range)
    fold.chunks = file.chunks.slice(chunkIndex(index), chunkIndex(index + count) + 1)
  }
}

// Include hidden originals and previews without copying the entire diff for each query.
function* searchableRows({path, chunks}) {
  yield path
  for (const {rows} of chunks) yield* rows
}

// Search paths, previews and originals in order, keeping one result per matching row.
function searchRows(files, query) {
  const pattern = query ? new RegExp(query.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "giu") : null
  const results = []
  let total = 0
  for (const file of files) {
    const start = total
    for (const row of searchableRows(file)) {
      row.hits = 0
      if (!pattern) continue
      // Count even very common matches without keeping a string for each hit.
      while (pattern.test(row.text)) row.hits++
      if (!row.hits) continue
      row.first = total
      results.push({file, row})
      total += row.hits
    }
    file.hits = total - start
  }
  return {pattern, results, total, active: -1}
}

// Yield only the active highlight on dense rows to keep the amount of markup bounded.
function* highlights({text, first, hits}, {pattern, active}) {
  if (!hits) return
  const dense = hits > 64
  if (dense && (active < first || active >= first + hits)) return
  for (const {index, 0: match} of text.matchAll(pattern)) {
    const current = first++ === active
    if (!dense || current) yield {index, match, current}
    if (dense && current) return
  }
}

// Build a detached element from child nodes and literal text, including untrusted diff content.
function element(tag, className, ...children) {
  const node = document.createElement(tag)
  if (className) node.className = className
  if (children.length) node.append(...children)
  return node
}

// Paint a row in one pass, letting search highlights span syntax tokens.
function paint(node, row, search) {
  const {text, styles = []} = row
  let offset = 0
  let token = 0

  // Append styled text up to the next highlight or end of the row.
  function until(end) {
    while (offset < end) {
      while (styles[token]?.end <= offset) token++
      const style = styles[token]
      const styled = style?.start <= offset
      const stop = Math.min(end, styled ? style.end : style?.start ?? end)
      const part = text.slice(offset, stop)
      node.append(styled ? element("span", `tok-${style.class}`, part) : part)
      offset = stop
    }
  }

  for (const {index, match, current} of highlights(row, search)) {
    until(index)
    node.append(element("mark", current ? "current" : "", match))
    offset = index + match.length
  }
  until(text.length)
  return node
}

// Build an accessible disclosure for the preview or its expanded lines.
function foldButton(row, search) {
  const preview = element("code", "replacement")
  if (row.open) preview.textContent = "Collapse"
  else paint(preview, row, search)
  const button = element("button", `line fold-line ${row.kind}`,
    element("span", "fold-gutter", element("span", "chevron")),
    element("span", "marker fold-marker", row.focus ? "!" : "~"), preview)
  button.type = "button"
  button.fold = row
  button.setAttribute("aria-expanded", row.open)
  button.title = row.open ? "Collapse original diff" : "Show original diff"
  if (row.focus) button.title += ` · ${row.focus} review focus`
  return button
}

// Render one visible preview, annotation or source line.
function renderRow(row, search) {
  const {kind} = row
  if (row.count) return foldButton(row, search)
  if (["header", "note", "meta"].includes(kind)) {
    return paint(element("div", kind === "header" ? "diff-heading" : "line-note"), row, search)
  }
  const lineClass = {"+": "line insert", "-": "line delete"}[kind] ?? "line"
  return element("div", lineClass,
    element("span", "number", row.old ?? ""), element("span", "number", row.new ?? ""),
    element("span", "marker", kind), paint(element("code"), row, search))
}

// Reuse the original directory and filename nodes when a path has no matches.
function repaintPath(path, search) {
  if (!path.hits) return path.node.replaceChildren(...path.original)
  path.node.replaceChildren()
  paint(path.node, path, search)
}

// Coalesce repeated scroll events into one update per frame.
function oncePerFrame(update) {
  let pending = false
  return () => {
    if (pending) return
    pending = true
    requestAnimationFrame(() => {
      pending = false
      update()
    })
  }
}

// Find the last heading above the sticky bar without measuring every file.
function fileAtEdge(files, edge) {
  let low = 0, high = files.length
  while (low + 1 < high) {
    const mid = Math.floor((low + high) / 2)
    if (files[mid].node.getBoundingClientRect().top <= edge) low = mid
    else high = mid
  }
  return files[low]
}

// Connect the sidebar, hash links and file headings and return the sidebar selection handler.
function setupNavigation(files) {
  const list = document.querySelector("#file-list")
  const toggle = document.querySelector("#toggle-files")
  const topbar = document.querySelector(".topbar")
  const byHash = new Map(files.map(file => [`#${file.node.id}`, file]))
  const anyOpen = () => files.some(file => file.node.open)
  let selected = files[0]

  // Scroll the selected link or its outermost closed folder into the sidebar viewport.
  function select(file) {
    if (file !== selected) {
      selected.link.removeAttribute("aria-current")
      file.link.setAttribute("aria-current", "location")
      selected = file
    }
    if (file.link.parentElement.hidden) return
    const target = file.folders.find(folder => !folder.open) ?? file.link
    const bounds = target.getBoundingClientRect()
    const viewport = list.getBoundingClientRect()
    if (bounds.top < viewport.top || bounds.bottom > viewport.bottom) {
      list.scrollTop += bounds.top - viewport.top - viewport.height / 2
    }
  }

  // Reveal the requested file even when the user follows the same link twice.
  function followHash() {
    const file = byHash.get(location.hash)
    if (!file) return
    revealFile(file)
    file.node.scrollIntoView({block: "start"})
    select(file)
  }

  // Save each batch of disclosures before a reload can interrupt native toggle events.
  const observer = new MutationObserver(changes => {
    for (const {target} of changes) {
      const file = byHash.get(`#${target.id}`)
      if (target.open !== file.savedOpen) saveFileState(file)
      file.link.classList.toggle("closed", !target.open)
      if (!target.open && location.hash === file.link.hash) history.replaceState(null, "", location.href.split("#")[0])
    }
    updateToggle()
  })

  // Tree order can differ from patch order when a folder's files are interleaved.
  for (const link of list.querySelectorAll("a")) {
    const file = byHash.get(link.hash)
    file.link = link
    link.classList.toggle("closed", !file.node.open)
    observer.observe(file.node, {attributeFilter: ["open"]})
  }
  list.onclick = event => {
    const link = event.target.closest("a")
    if (!link || event.ctrlKey || event.shiftKey || event.metaKey || event.altKey) return
    event.preventDefault()
    if (location.hash !== link.hash) history.pushState(null, "", link.hash)
    followHash()
  }
  const folders = Array.from(list.querySelectorAll(".folder"), node => {
    const members = Array.from(node.querySelectorAll("a"), link => byHash.get(link.hash))
    return connectFolder(node, members)
  })
  syncFolders(folders)
  setupFilter(list, files, folders)

  // Reflect the restored file state and subsequent changes in the bulk control.
  function updateToggle() {
    toggle.textContent = anyOpen() ? "Collapse files" : "Expand files"
  }
  toggle.onclick = () => {
    const open = !anyOpen()
    for (const {node} of files) node.open = open
  }
  updateToggle()
  window.addEventListener("hashchange", followHash)
  followHash()
  window.addEventListener("scroll", oncePerFrame(() => {
    const edge = topbar.offsetHeight + 24
    const {top, bottom} = selected.node.getBoundingClientRect()
    // Preserve a short selected file when the page ends before it can reach the header.
    const atEnd = scrollY + innerHeight >= document.documentElement.scrollHeight - 1
    if (scrollY && bottom > edge && top <= innerHeight && (top <= edge || atEnd)) return
    const file = fileAtEdge(files, edge)
    if (file !== selected) select(file)
  }), {passive: true})

  return select
}

// Keep filtering independent of full-diff search and saved file choices.
function setupFilter(list, files, folders) {
  const input = document.querySelector("#find-file")

  // Show the number of matching files and reset scrolling after each edit.
  function filter() {
    const count = filterFiles(files, folders, input.value)
    document.querySelector(".count").textContent = input.value ? `${count} / ${files.length}` : files.length
    document.querySelector(".no-files").hidden = count !== 0
    list.scrollTop = 0
  }

  input.oninput = filter
  document.querySelector("#clear-file").onclick = () => clearSearch(input, filter)
  input.onkeydown = event => {
    if (event.isComposing) return
    if (event.key === "Escape") clearSearch(input, filter)
    else if (event.key === "Enter") list.querySelector("li:not([hidden]) > a")?.click()
    else return
    event.preventDefault()
  }
}

// Render nearby rows and reserve space for the rest of the review.
function startReview(controls) {
  const mounted = new Set()
  let search = {}
  const visible = row => !row.parent || row.parent.open

  // Replace a placeholder with just the rows visible under the current folds.
  function mount(chunk) {
    const rows = chunk.rows.filter(visible)
    chunk.node.hidden = !rows.length
    chunk.node.style.height = ""
    chunk.node.replaceChildren(...rows.map(row => {
      const line = renderRow(row, search)
      line.dataset.row = row.index
      return line
    }))
    mounted.add(chunk)
  }

  // Refresh a visible chunk or reserve an estimated height for its placeholder.
  function resize(chunk) {
    if (mounted.has(chunk)) return mount(chunk)
    let lines = 0
    for (const row of chunk.rows) {
      if (visible(row)) lines += row.count && !row.open ? 3 : 1
    }
    chunk.node.hidden = !lines
    chunk.node.style.height = `${lines * 1.65}em`
  }

  const observer = new IntersectionObserver(entries => {
    for (const {target, isIntersecting} of entries) {
      const {chunk} = target
      if (isIntersecting && chunk.file.node.open && !target.hidden) {
        if (!mounted.has(chunk)) mount(chunk)
      } else if (mounted.delete(chunk)) {
        const {height} = target.getBoundingClientRect()
        target.replaceChildren()
        if (height) target.style.height = `${height}px`
        else resize(chunk)
      }
    }
  }, {rootMargin: "600px 0px"})

  // Persist a fold change and refresh every chunk it covers.
  function setFold(row, open) {
    if (row.open === open) return
    row.open = open
    saveFileState(row.chunk.file)
    row.chunks.forEach(resize)
  }

  // Restore file state and observe the placeholders for on-demand rendering.
  function initFile(node) {
    const heading = node.querySelector(".file-path")
    const path = {node: heading, text: heading.textContent, original: [...heading.childNodes]}
    const file = {node, key: `crumb:viewer:v1:${node.dataset.key}`, folders: [], path}
    const diff = node.querySelector(".diff")
    const rows = JSON.parse(diff.querySelector("script").textContent) ?? []
    groupRows(file, rows, restoreFileState(file))
    diff.replaceChildren()
    for (const chunk of file.chunks) {
      chunk.node = element("div", "chunk")
      chunk.node.chunk = chunk
      resize(chunk)
      diff.append(chunk.node)
      observer.observe(chunk.node)
    }
    return file
  }

  // A single click handler survives replacing the rows of any chunk.
  document.querySelector("#review").onclick = event => {
    const button = event.target.closest("button.fold-line")
    if (!button) return
    const {fold} = button
    const {top} = button.getBoundingClientRect()
    setFold(fold, !fold.open)
    const replacement = fold.chunk.node.querySelector(`[data-row="${fold.index}"]`)
    replacement.focus({preventScroll: true})
    window.scrollBy(0, replacement.getBoundingClientRect().top - top)
  }

  const files = Array.from(document.querySelectorAll(".file"), initFile)
  const select = setupNavigation(files)
  const hasFolds = files.some(file => file.folds.length)
  for (const [id, open] of [["expand-all", true], ["collapse-all", false]]) {
    const button = document.getElementById(id)
    button.hidden = !hasFolds
    button.onclick = () => {
      for (const file of files) {
        if (open) file.node.open = true
        for (const row of file.folds) row.open = open
        saveFileState(file)
        file.chunks.forEach(resize)
      }
    }
  }
  controls.hidden = false

  // Show the active hit, expanding original lines or collapsing a matching preview.
  function show({file, row}) {
    document.querySelector("mark.current")?.classList.remove("current")
    revealFile(file)
    if (row.parent) setFold(row.parent, true)
    if (row.count) setFold(row, false)
    if (row.chunk) mount(row.chunk)
    else repaintPath(file.path, search)
    select(file)
    const root = row.chunk?.node ?? row.node
    root.querySelector("mark.current").scrollIntoView({block: "center"})
  }

  // Repaint the counts, path highlights and mounted chunks for a new query.
  function refresh(query) {
    search = searchRows(files, query)
    for (const file of files) {
      const badge = file.link.querySelector(".hits")
      badge.hidden = !file.hits
      badge.textContent = file.hits
      repaintPath(file.path, search)
    }
    mounted.forEach(mount)
    return search
  }

  setupSearch(refresh, show)
}

// Wire up literal diff search, including shortcuts and navigation during the typing delay.
function setupSearch(refresh, show) {
  const input = document.querySelector("#find")
  const output = document.querySelector('output[for="find"]')
  const previous = document.querySelector("#prev")
  const next = document.querySelector("#next")
  let timer, search

  // A fresh query starts at the first match, or the last for Shift-Enter.
  function update(step = 0) {
    if (!step || timer) {
      clearTimeout(timer)
      timer = null
      search = refresh(input.value)
      previous.disabled = next.disabled = !search.total
      search.active = step < 0 ? search.total - 1 : 0
    } else if (search?.total) {
      search.active = (search.active + step + search.total) % search.total
    }
    if (!search?.total) {
      output.textContent = input.value ? "No matches" : ""
      return
    }
    output.textContent = `${search.active + 1} / ${search.total}`
    show(search.results.findLast(({row}) => row.first <= search.active))
  }

  for (const box of document.querySelectorAll(".search")) box.hidden = false
  document.querySelector("#clear-find").onclick = () => clearSearch(input, update)
  input.oninput = () => {
    clearTimeout(timer)
    if (input.value) timer = setTimeout(update, 120)
    else update()
  }
  previous.onclick = () => update(-1)
  next.onclick = () => update(1)
  document.addEventListener("keydown", event => {
    if (event.defaultPrevented || event.isComposing) return
    const {key, target, ctrlKey, metaKey, shiftKey} = event
    const find = (ctrlKey || metaKey) && key.toLowerCase() === "f"
    if (find || (key === "/" && target.tagName !== "INPUT")) {
      input.focus()
      input.select()
    } else if (key === "Escape" && (input.value || target === input)) {
      input.value = ""
      update()
      input.blur()
    } else if ((key === "Enter" && target === input) || key === "F3") {
      update(shiftKey ? -1 : 1)
    } else return
    event.preventDefault()
  })
}

const controls = document.querySelector(".controls")
if (controls) startReview(controls)
