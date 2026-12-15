const board = document.getElementById("board");
const addBtn = document.getElementById("add-btn");
const authScreen = document.getElementById("auth-screen");
const app = document.getElementById("app");
const authForm = document.getElementById("auth-form");
const authUsername = document.getElementById("auth-username");
const authPassword = document.getElementById("auth-password");
const authError = document.getElementById("auth-error");
const registerBtn = document.getElementById("register-btn");
const logoutBtn = document.getElementById("logout-btn");
const whoami = document.getElementById("whoami");
const spaceTitle = document.getElementById("space-title");
const mySpacesEl = document.getElementById("my-spaces");
const searchSpacesEl = document.getElementById("search-spaces");
const spaceSearch = document.getElementById("space-search");
const createSpaceForm = document.getElementById("create-space-form");
const createSpaceName = document.getElementById("create-space-name");
const createSpaceError = document.getElementById("create-space-error");
const mySpacesBlock = document.getElementById("my-spaces-block");
const toggleMySpaces = document.getElementById("toggle-my-spaces");
const MY_SPACES_COLLAPSED_KEY = "sticky_my_spaces_collapsed";

const COLORS = ["#ffe566", "#ff9aa8", "#9ad7ff", "#c5f2a2", "#ffd4a3", "#e8c5ff"];

let currentUser = null;
let currentSpace = null;
let mySpaces = [];
let notes = [];
let dragState = null;
let saveTimers = new Map();
let searchTimer = null;
let relativeTimer = null;

function colorFor(id) {
  return COLORS[id % COLORS.length];
}

function formatRelativeTime(iso) {
  if (!iso) return "";
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return "";
  const seconds = Math.max(0, Math.floor((Date.now() - then) / 1000));
  if (seconds < 5) return "just now";
  if (seconds < 60) return `${seconds}s ago`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;
  const days = Math.floor(hours / 24);
  if (days < 7) return `${days}d ago`;
  return new Date(iso).toLocaleDateString();
}

function noteTimestamp(note) {
  return note.updated_at || note.created_at;
}

function refreshRelativeTimes() {
  board.querySelectorAll(".note-time").forEach((el) => {
    const iso = el.dataset.time;
    if (iso) el.textContent = formatRelativeTime(iso);
  });
}

function startRelativeTimer() {
  if (relativeTimer) return;
  relativeTimer = setInterval(refreshRelativeTimes, 1000);
}

function stopRelativeTimer() {
  if (!relativeTimer) return;
  clearInterval(relativeTimer);
  relativeTimer = null;
}

function showAuthError(message) {
  authError.hidden = !message;
  authError.textContent = message || "";
}

function setLoggedIn(user) {
  currentUser = user;
  whoami.textContent = user ? `@${user.username}` : "";
  authScreen.classList.toggle("hidden", !!user);
  app.classList.toggle("hidden", !user);
}

async function api(path, options = {}) {
  const res = await fetch(path, {
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", ...(options.headers || {}) },
    ...options,
  });
  if (res.status === 204) return null;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const err = new Error(data.error || res.statusText);
    err.status = res.status;
    throw err;
  }
  return data;
}

function scheduleSave(id, patch) {
  clearTimeout(saveTimers.get(id));
  saveTimers.set(
    id,
    setTimeout(async () => {
      try {
        const updated = await api(`/api/notes/${id}`, {
          method: "PUT",
          body: JSON.stringify(patch),
        });
        const idx = notes.findIndex((n) => n.id === id);
        if (idx >= 0) notes[idx] = updated;
        const timeEl = board.querySelector(`.note[data-id="${id}"] .note-time`);
        if (timeEl && updated) {
          const iso = noteTimestamp(updated);
          timeEl.dataset.time = iso;
          timeEl.textContent = formatRelativeTime(iso);
        }
      } catch (err) {
        console.error(err);
        if (err.status === 401) setLoggedIn(null);
      }
    }, 250)
  );
}

function renderNote(note) {
  const el = document.createElement("article");
  el.className = "note";
  el.dataset.id = String(note.id);
  el.style.left = `${note.x}px`;
  el.style.top = `${note.y}px`;
  el.style.setProperty("--note-color", note.color || colorFor(note.id));

  const mine = currentUser && note.user_id === currentUser.id;

  const textarea = document.createElement("textarea");
  textarea.value = note.text || "";
  textarea.placeholder = mine ? "Write something…" : "";
  textarea.spellcheck = true;
  textarea.readOnly = !mine;

  const meta = document.createElement("div");
  meta.className = "note-meta";

  const info = document.createElement("div");
  info.className = "note-info";

  const author = document.createElement("span");
  author.className = "note-author";
  author.textContent = note.username || "unknown";

  const time = document.createElement("span");
  time.className = "note-time";
  const iso = noteTimestamp(note);
  time.dataset.time = iso;
  time.textContent = formatRelativeTime(iso);
  time.title = iso ? new Date(iso).toLocaleString() : "";

  info.append(author, time);
  meta.appendChild(info);

  if (mine) {
    const menuWrap = document.createElement("div");
    menuWrap.className = "note-menu";

    const menuBtn = document.createElement("button");
    menuBtn.type = "button";
    menuBtn.className = "note-menu-btn";
    menuBtn.setAttribute("aria-label", "Note options");
    menuBtn.setAttribute("aria-expanded", "false");
    menuBtn.innerHTML = '<span class="note-menu-dots" aria-hidden="true"></span>';

    const menu = document.createElement("div");
    menu.className = "note-menu-pop";

    const frontBtn = document.createElement("button");
    frontBtn.type = "button";
    frontBtn.className = "note-menu-item";
    frontBtn.innerHTML = '<span class="note-menu-icon note-menu-up" aria-hidden="true"></span><span>Bring forward</span>';

    const backBtn = document.createElement("button");
    backBtn.type = "button";
    backBtn.className = "note-menu-item";
    backBtn.innerHTML = '<span class="note-menu-icon note-menu-down" aria-hidden="true"></span><span>Send back</span>';

    const delBtn = document.createElement("button");
    delBtn.type = "button";
    delBtn.className = "note-menu-item note-menu-danger";
    delBtn.textContent = "Delete";

    menu.append(frontBtn, backBtn, delBtn);
    menuWrap.append(menuBtn, menu);
    el.appendChild(menuWrap);

    const closeMenu = () => {
      menu.classList.remove("is-open");
      menuBtn.setAttribute("aria-expanded", "false");
    };

    const closeAllMenus = () => {
      board.querySelectorAll(".note-menu-pop").forEach((pop) => {
        pop.classList.remove("is-open");
      });
      board.querySelectorAll(".note-menu-btn").forEach((btn) => {
        btn.setAttribute("aria-expanded", "false");
      });
    };

    menuWrap.addEventListener("pointerdown", (e) => e.stopPropagation());
    menuBtn.addEventListener("click", (e) => {
      e.stopPropagation();
      const willOpen = !menu.classList.contains("is-open");
      closeAllMenus();
      if (willOpen) {
        menu.classList.add("is-open");
        menuBtn.setAttribute("aria-expanded", "true");
      }
    });

    frontBtn.addEventListener("click", (e) => {
      e.stopPropagation();
      const maxZ = Math.max(
        1,
        ...[...board.querySelectorAll(".note")].map((n) => Number(n.style.zIndex || 1))
      );
      el.style.zIndex = String(maxZ + 1);
      closeMenu();
    });

    backBtn.addEventListener("click", (e) => {
      e.stopPropagation();
      const minZ = Math.min(
        1,
        ...[...board.querySelectorAll(".note")].map((n) => Number(n.style.zIndex || 1))
      );
      el.style.zIndex = String(Math.max(1, minZ - 1));
      closeMenu();
    });

    delBtn.addEventListener("click", async (e) => {
      e.stopPropagation();
      closeMenu();
      try {
        await api(`/api/notes/${note.id}`, { method: "DELETE" });
        notes = notes.filter((n) => n.id !== note.id);
        el.remove();
      } catch (err) {
        console.error(err);
      }
    });
  }

  el.append(textarea, meta);
  board.appendChild(el);

  textarea.addEventListener("pointerdown", (e) => e.stopPropagation());
  if (mine) {
    textarea.addEventListener("input", () => {
      scheduleSave(note.id, { text: textarea.value });
    });
  }

  el.addEventListener("pointerdown", (e) => {
    if (!mine) return;
    if (e.target === textarea || e.target.closest(".note-menu")) return;
    e.preventDefault();
    el.setPointerCapture(e.pointerId);
    el.classList.add("dragging");
    dragState = {
      id: note.id,
      el,
      startX: e.clientX,
      startY: e.clientY,
      origX: el.offsetLeft,
      origY: el.offsetTop,
      moved: false,
    };
  });
}

document.addEventListener("pointerdown", (e) => {
  if (e.target.closest(".note-menu")) return;
  board.querySelectorAll(".note-menu-pop").forEach((pop) => {
    pop.classList.remove("is-open");
  });
  board.querySelectorAll(".note-menu-btn").forEach((btn) => {
    btn.setAttribute("aria-expanded", "false");
  });
});

function clearBoard() {
  board.querySelectorAll(".note").forEach((n) => n.remove());
}

function renderAll() {
  clearBoard();
  notes.forEach(renderNote);
}

function spaceLabel(space) {
  if (!space) return "Space";
  if (space.kind === "personal") return "Your personal space";
  return `${space.name} · public`;
}

function renderSpaceList(target, spaces, { emptyText }) {
  target.innerHTML = "";
  if (!spaces.length) {
    const li = document.createElement("li");
    li.className = "space-empty";
    li.textContent = emptyText;
    target.appendChild(li);
    return;
  }

  spaces.forEach((space) => {
    const li = document.createElement("li");
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "space-item";
    if (currentSpace && space.id === currentSpace.id) btn.classList.add("active");

    const top = document.createElement("span");
    top.className = "space-item-top";

    const name = document.createElement("span");
    name.className = "space-item-name";
    name.textContent = space.kind === "personal" ? "Personal" : space.name;

    const kind = document.createElement("span");
    kind.className = `space-kind space-kind-${space.kind}`;
    kind.textContent = space.kind === "personal" ? "private" : "public";

    top.append(name, kind);

    const meta = document.createElement("span");
    meta.className = "space-item-meta";
    meta.textContent = space.kind === "personal" ? "Only visible to you" : `by @${space.owner_name}`;

    btn.append(top, meta);
    btn.addEventListener("click", () => selectSpace(space));
    li.appendChild(btn);
    target.appendChild(li);
  });
}

function renderMySpaces() {
  renderSpaceList(mySpacesEl, mySpaces, { emptyText: "No spaces yet" });
}

async function selectSpace(space) {
  currentSpace = space;
  spaceTitle.textContent = spaceLabel(space);
  renderMySpaces();
  await loadBoard();
}

async function loadMySpaces() {
  mySpaces = await api("/api/spaces");
  renderMySpaces();
  if (!currentSpace) {
    const personal = mySpaces.find((s) => s.kind === "personal") || mySpaces[0];
    if (personal) await selectSpace(personal);
  } else {
    const match = mySpaces.find((s) => s.id === currentSpace.id);
    if (match) currentSpace = match;
    spaceTitle.textContent = spaceLabel(currentSpace);
    renderMySpaces();
  }
}

async function searchSpaces(query) {
  const spaces = await api(`/api/spaces/search?q=${encodeURIComponent(query || "")}`);
  renderSpaceList(searchSpacesEl, spaces, {
    emptyText: query ? "No public spaces match that" : "No public spaces yet",
  });
}

async function createNote(x, y) {
  if (!currentSpace) return;
  const color = COLORS[Math.floor(Math.random() * COLORS.length)];
  const note = await api("/api/notes", {
    method: "POST",
    body: JSON.stringify({ space_id: currentSpace.id, text: "", x, y, color }),
  });
  notes.push(note);
  renderNote(note);
  const el = board.querySelector(`[data-id="${note.id}"] textarea`);
  if (el) el.focus();
}

board.addEventListener("pointermove", (e) => {
  if (!dragState) return;
  const rect = board.getBoundingClientRect();
  let x = dragState.origX + (e.clientX - dragState.startX);
  let y = dragState.origY + (e.clientY - dragState.startY);
  x = Math.max(0, Math.min(x, rect.width - 40));
  y = Math.max(0, Math.min(y, rect.height - 40));
  dragState.el.style.left = `${x}px`;
  dragState.el.style.top = `${y}px`;
  dragState.x = x;
  dragState.y = y;
  dragState.moved = true;
});

board.addEventListener("pointerup", () => {
  if (!dragState) return;
  const { id, el, x, y, moved } = dragState;
  el.classList.remove("dragging");
  if (moved) scheduleSave(id, { x, y });
  dragState = null;
});

board.addEventListener("click", async (e) => {
  if (e.target !== board) return;
  if (dragState?.moved) return;
  const rect = board.getBoundingClientRect();
  const x = e.clientX - rect.left - 90;
  const y = e.clientY - rect.top - 20;
  try {
    await createNote(Math.max(8, x), Math.max(8, y));
  } catch (err) {
    console.error(err);
  }
});

addBtn.addEventListener("click", async () => {
  const rect = board.getBoundingClientRect();
  const x = 40 + Math.random() * Math.max(40, rect.width - 220);
  const y = 40 + Math.random() * Math.max(40, rect.height - 220);
  try {
    await createNote(x, y);
  } catch (err) {
    console.error(err);
  }
});

authForm.addEventListener("submit", async (e) => {
  e.preventDefault();
  showAuthError("");
  try {
    const user = await api("/api/auth/login", {
      method: "POST",
      body: JSON.stringify({
        username: authUsername.value,
        password: authPassword.value,
      }),
    });
    setLoggedIn(user);
    currentSpace = null;
    await loadMySpaces();
    await searchSpaces("");
  } catch (err) {
    showAuthError(err.message || "Login failed");
  }
});

registerBtn.addEventListener("click", async () => {
  showAuthError("");
  try {
    const user = await api("/api/auth/register", {
      method: "POST",
      body: JSON.stringify({
        username: authUsername.value,
        password: authPassword.value,
      }),
    });
    setLoggedIn(user);
    currentSpace = null;
    await loadMySpaces();
    await searchSpaces("");
  } catch (err) {
    showAuthError(err.message || "Could not create account");
  }
});

logoutBtn.addEventListener("click", async () => {
  try {
    await api("/api/auth/logout", { method: "POST" });
  } catch (err) {
    console.error(err);
  }
  notes = [];
  mySpaces = [];
  currentSpace = null;
  clearBoard();
  mySpacesEl.innerHTML = "";
  searchSpacesEl.innerHTML = "";
  stopRelativeTimer();
  setLoggedIn(null);
  authPassword.value = "";
});

createSpaceForm.addEventListener("submit", async (e) => {
  e.preventDefault();
  createSpaceError.hidden = true;
  try {
    const space = await api("/api/spaces", {
      method: "POST",
      body: JSON.stringify({ name: createSpaceName.value }),
    });
    createSpaceName.value = "";
    await loadMySpaces();
    await selectSpace(space);
    await searchSpaces(spaceSearch.value);
  } catch (err) {
    createSpaceError.hidden = false;
    createSpaceError.textContent = err.message || "Could not create space";
  }
});

spaceSearch.addEventListener("input", () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => {
    searchSpaces(spaceSearch.value).catch((err) => console.error(err));
  }, 200);
});

function setMySpacesCollapsed(collapsed) {
  mySpacesBlock.classList.toggle("is-collapsed", collapsed);
  toggleMySpaces.setAttribute("aria-expanded", collapsed ? "false" : "true");
  localStorage.setItem(MY_SPACES_COLLAPSED_KEY, collapsed ? "1" : "0");
}

toggleMySpaces.addEventListener("click", () => {
  const collapsed = !mySpacesBlock.classList.contains("is-collapsed");
  setMySpacesCollapsed(collapsed);
});

if (localStorage.getItem(MY_SPACES_COLLAPSED_KEY) === "1") {
  setMySpacesCollapsed(true);
}

async function loadBoard() {
  if (!currentSpace) {
    notes = [];
    renderAll();
    stopRelativeTimer();
    return;
  }
  notes = await api(`/api/notes?space_id=${currentSpace.id}`);
  renderAll();
  startRelativeTimer();
}

async function boot() {
  try {
    const user = await api("/api/auth/me");
    setLoggedIn(user);
    await loadMySpaces();
    await searchSpaces("");
  } catch (err) {
    setLoggedIn(null);
  }
}

boot().catch((err) => console.error(err));
