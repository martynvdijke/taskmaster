'use strict';

/* Taskmaster Points — admin console.
   Login gate, score staging, CSV import and cast management. */

const A = {
  authed: false,
  state: null,
  uploadEpisodeId: null,
  ledgerEpisodeId: null,
  subjectType: 'person',
  selectedSubject: { person: null, team: null },
  selectedTaskId: null,
  draft: [],
  draftSeq: 0,
  csvResult: null,
  teamChecked: new Set(),
  peopleSignature: '',
  lastFocusTaskEpisode: null,
  taskDrafts: new Map(),
  editingPersonId: null,
  editingTeamId: null,
  editingEpisodeId: null,
  editTeamMembers: new Set(),
  photoVersion: 0,
  hasPasswordOverride: false,
  undoAvailable: false,
  canUndo: false,
  importData: null,
  leaving: false,
  auditEntries: [],
  auditTotal: 0,
  auditOffset: 0,
  auditLimit: 50
};

const PHOTO_TYPES = ['image/jpeg', 'image/png', 'image/gif', 'image/webp'];
const MAX_PHOTO_BYTES = 2 << 20;

const $ = (id) => document.getElementById(id);

/* ---------- helpers ---------- */

function esc(value) {
  return String(value == null ? '' : value).replace(/[&<>"']/g, (ch) => ({
    '&': '&amp;',
    '<': '&lt;',
    '>': '&gt;',
    '"': '&quot;',
    "'": '&#39;'
  }[ch]));
}

function num(value) {
  const n = Number(value);
  return Number.isFinite(n) ? n : 0;
}

const POINT_FORMAT = new Intl.NumberFormat('en-GB', { maximumFractionDigits: 0 });
const DATE_FORMAT = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', year: 'numeric' });

function formatPoints(value) {
  return POINT_FORMAT.format(num(value));
}

function formatDate(iso) {
  if (!iso) return null;
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(String(iso));
  if (!match) return String(iso);
  const date = new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]));
  if (Number.isNaN(date.getTime())) return String(iso);
  return DATE_FORMAT.format(date);
}

function initials(name) {
  const parts = String(name == null ? '' : name).trim().split(/\s+/).filter(Boolean);
  if (!parts.length) return '?';
  const first = parts[0].charAt(0);
  const last = parts.length > 1 ? parts[parts.length - 1].charAt(0) : '';
  return (first + last).toUpperCase();
}

function adminPhotoSrc(url) {
  const raw = String(url || '').trim();
  if (!raw) return '';
  const sep = raw.includes('?') ? '&' : '?';
  return `${raw}${sep}v=${A.photoVersion}`;
}

function avatarMarkup(name, photoUrl, options = {}) {
  const team = Boolean(options.team);
  const color = options.color || (team ? '#e0b04a' : '#d7443e');
  const classes = ['avatar'];
  if (team) classes.push('avatar--team');
  if (photoUrl) classes.push('avatar--photo');
  const label = name || (team ? 'Team' : 'Contestant');
  if (photoUrl) {
    return `<span class="${classes.join(' ')}" style="--avatar-color:${esc(color)}" aria-hidden="true">` +
      `<img class="avatar-img" src="${esc(adminPhotoSrc(photoUrl))}" alt="${esc(label)}" loading="lazy" decoding="async"></span>`;
  }
  return `<span class="${classes.join(' ')}" style="--avatar-color:${esc(color)}" aria-hidden="true">${esc(initials(label))}</span>`;
}

function normalizeState(raw) {
  const source = raw && typeof raw === 'object' ? raw : {};

  const people = Array.isArray(source.people)
    ? source.people.filter(Boolean).map((person) => ({
        id: num(person.id),
        name: String(person.name == null ? '' : person.name),
        email: String(person.email == null ? '' : person.email),
        photoUrl: String(person.photoUrl == null ? '' : person.photoUrl)
      }))
    : [];

  const teams = Array.isArray(source.teams)
    ? source.teams.filter(Boolean).map((team) => ({
        id: num(team.id),
        name: String(team.name == null ? '' : team.name),
        memberIds: Array.isArray(team.memberIds) ? team.memberIds.map(num) : [],
        photoUrl: String(team.photoUrl == null ? '' : team.photoUrl)
      }))
    : [];

  const episodes = Array.isArray(source.episodes)
    ? source.episodes.filter(Boolean).map((episode) => ({
        id: num(episode.id),
        number: num(episode.number),
        name: String(episode.name == null ? '' : episode.name),
        playedOn: episode.playedOn == null ? null : String(episode.playedOn),
        tasks: Array.isArray(episode.tasks)
          ? episode.tasks.filter(Boolean).map((task) => ({
              id: num(task.id),
              episodeId: task.episodeId == null ? num(episode.id) : num(task.episodeId),
              title: String(task.title == null ? '' : task.title)
            }))
          : []
      }))
    : [];

  const scores = Array.isArray(source.scores)
    ? source.scores.filter(Boolean).map((score) => ({
        id: num(score.id),
        episodeId: num(score.episodeId),
        taskId: score.taskId == null ? null : num(score.taskId),
        personId: score.personId == null ? null : num(score.personId),
        teamId: score.teamId == null ? null : num(score.teamId),
        points: num(score.points)
      }))
    : [];

  return { people, teams, episodes, scores };
}

function sortedEpisodes(state) {
  return [...state.episodes].sort((a, b) => a.number - b.number || a.id - b.id);
}

function findEpisode(id) {
  if (!A.state || id == null) return null;
  return A.state.episodes.find((episode) => episode.id === id) || null;
}

function episodeLabel(episode) {
  if (!episode) return 'this episode';
  return `Episode ${episode.number}${episode.name ? ` — ${episode.name}` : ''}`;
}

function personById(id) {
  if (!A.state) return null;
  return A.state.people.find((person) => person.id === id) || null;
}

function teamById(id) {
  if (!A.state) return null;
  return A.state.teams.find((team) => team.id === id) || null;
}

function csvField(value) {
  const text = String(value == null ? '' : value);
  if (/[",\n]/.test(text)) return `"${text.replace(/"/g, '""')}"`;
  return text;
}

/* ---------- network ---------- */

async function api(path, options = {}) {
  const request = {
    method: options.method || 'GET',
    credentials: 'same-origin',
    cache: 'no-store',
    headers: { Accept: 'application/json' }
  };

  if (options.body instanceof FormData) {
    /* Let the browser set the multipart boundary. */
    request.body = options.body;
  } else if (options.body !== undefined) {
    request.headers['Content-Type'] = 'application/json';
    request.body = JSON.stringify(options.body);
  }

  let response;
  try {
    response = await fetch(path, request);
  } catch (error) {
    throw new Error('Network error — check the server and try again.');
  }

  let payload = null;
  try {
    const text = await response.text();
    if (text) payload = JSON.parse(text);
  } catch (error) {
    payload = null;
  }

  return { ok: response.ok, status: response.status, data: payload };
}

async function adminRequest(path, options) {
  const result = await api(path, options);

  if (result.status === 401) {
    handleSessionLost();
    throw new Error('Your session expired. Sign in again.');
  }

  if (!result.ok) {
    const message = result.data && result.data.error
      ? result.data.error
      : `Request failed (${result.status}).`;
    throw new Error(message);
  }

  return result.data;
}

/* ---------- feedback ---------- */

function toast(message, type = 'success', action = null) {
  const host = $('toasts');
  if (!host) return;
  const node = document.createElement('div');
  const variant = type === 'error' ? 'error' : type === 'info' ? 'info' : 'success';
  node.className = `toast toast--${variant}`;
  node.setAttribute('role', variant === 'error' ? 'alert' : 'status');

  const text = document.createElement('span');
  text.className = 'toast__text';
  text.textContent = message;
  node.appendChild(text);

  if (action && typeof action.onClick === 'function') {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'toast__action';
    button.textContent = action.label || 'Undo';
    button.addEventListener('click', () => {
      node.remove();
      action.onClick();
    });
    node.appendChild(button);
    node.classList.add('toast--with-action');
  }

  host.appendChild(node);
  const timeout = variant === 'error' ? 7000 : action ? 9000 : 4500;
  window.setTimeout(() => node.remove(), timeout);
}

function errorMessage(result) {
  return result && result.data && result.data.error
    ? result.data.error
    : `Request failed (${result ? result.status : 'unknown'}).`;
}

const UNAVAILABLE = [404, 405, 501];

function isUnavailable(status) {
  return UNAVAILABLE.includes(status);
}

function relativeTime(iso) {
  if (!iso) return null;
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return null;

  const diff = Date.now() - date.getTime();
  const ago = Math.abs(diff);
  const minute = 60000;
  const hour = 60 * minute;
  const day = 24 * hour;
  const units = [
    [365 * day, 'year'],
    [30 * day, 'month'],
    [day, 'day'],
    [hour, 'hour'],
    [minute, 'minute']
  ];

  if (ago < 45000) return diff >= 0 ? 'just now' : 'in a moment';
  for (const [size, unit] of units) {
    if (ago >= size) {
      const value = Math.round(ago / size);
      const label = `${value} ${unit}${value === 1 ? '' : 's'}`;
      return diff >= 0 ? `${label} ago` : `in ${label}`;
    }
  }
  return 'just now';
}

function formatBytes(bytes) {
  const value = num(bytes);
  if (value <= 0) return '—';
  if (value < 1024) return `${value} B`;
  if (value < 1024 * 1024) {
    const kb = value / 1024;
    return `${kb >= 100 ? Math.round(kb) : kb.toFixed(1)} KB`;
  }
  return `${(value / (1024 * 1024)).toFixed(1)} MB`;
}

function setError(id, message) {
  const node = $(id);
  if (!node) return;
  node.textContent = message || '';
  node.hidden = !message;
}

function report(errorId, error) {
  const message = error && error.message ? error.message : 'Something went wrong.';
  setError(errorId, message);
  toast(message, 'error');
}

function showBanner(message) {
  const banner = $('console-banner');
  if (!banner) return;
  banner.textContent = message || '';
  banner.hidden = !message;
}

const FORM_ERROR_IDS = ['upload-error', 'csv-error', 'episodes-error', 'people-error', 'teams-error', 'ledger-error', 'password-error', 'umami-error', 'backups-error', 'ranking-error', 'import-error'];

function clearFormErrors() {
  FORM_ERROR_IDS.forEach((id) => setError(id, ''));
}

function setBusy(button, busy) {
  if (!button) return;
  if (busy) {
    button.dataset.busy = '1';
    button.disabled = true;
    button.classList.add('is-busy');
    button.setAttribute('aria-busy', 'true');
  } else {
    delete button.dataset.busy;
    button.classList.remove('is-busy');
    button.removeAttribute('aria-busy');
    button.disabled = false;
  }
}

function setEnabled(button, enabled) {
  if (!button || button.dataset.busy === '1') return;
  button.disabled = !enabled;
}

function updateControls() {
  const hasState = Boolean(A.state);
  setEnabled($('add-row-btn'), hasState && A.uploadEpisodeId != null);
  setEnabled($('save-scores'), hasState && A.uploadEpisodeId != null && A.draft.length > 0);
  setEnabled($('discard-draft'), A.draft.length > 0);
  setEnabled($('episode-submit'), hasState);
  setEnabled($('person-submit'), hasState);
  setEnabled($('team-submit'), hasState);
  setEnabled($('csv-submit'), hasState);
  setEnabled($('csv-example'), true);
  setEnabled($('refresh-btn'), true);
}

/* ---------- state + selections ---------- */

async function refreshState() {
  const result = await api('/api/state');
  if (!result.ok) {
    const message = result.data && result.data.error
      ? result.data.error
      : `Could not load the current data (${result.status}).`;
    throw new Error(message);
  }
  A.state = normalizeState(result.data);
  syncSelections();
  renderAll();
}

async function refreshAfterMutation(label) {
  try {
    await refreshState();
    showBanner('');
    return true;
  } catch (error) {
    showBanner(`${label} was saved, but the latest data could not be loaded. Use “Refresh data” to try again. (${error.message})`);
    toast('Saved, but the screen could not refresh.', 'error');
    return false;
  }
}

function syncSelections() {
  if (!A.state) return;
  const episodes = sortedEpisodes(A.state);
  const episodeIds = new Set(episodes.map((episode) => episode.id));

  if (!episodeIds.has(A.uploadEpisodeId)) {
    A.uploadEpisodeId = episodes.length ? episodes[episodes.length - 1].id : null;
  }
  if (!episodeIds.has(A.ledgerEpisodeId)) {
    A.ledgerEpisodeId = episodes.length ? episodes[episodes.length - 1].id : null;
  }

  const uploadEpisode = findEpisode(A.uploadEpisodeId);
  if (A.selectedTaskId != null &&
      !(uploadEpisode && uploadEpisode.tasks.some((task) => task.id === A.selectedTaskId))) {
    A.selectedTaskId = null;
  }

  if (!A.state.people.some((person) => person.id === A.selectedSubject.person)) {
    A.selectedSubject.person = A.state.people.length ? A.state.people[0].id : null;
  }
  if (!A.state.teams.some((team) => team.id === A.selectedSubject.team)) {
    A.selectedSubject.team = A.state.teams.length ? A.state.teams[0].id : null;
  }

  const personIds = new Set(A.state.people.map((person) => person.id));
  for (const id of [...A.teamChecked]) {
    if (!personIds.has(id)) A.teamChecked.delete(id);
  }
  for (const episodeId of [...A.taskDrafts.keys()]) {
    if (!episodeIds.has(episodeId)) A.taskDrafts.delete(episodeId);
  }
}

/* ---------- render: score upload ---------- */

function fillEpisodeSelect(select, selectedId) {
  if (!select) return;
  const state = A.state;
  if (!state || !state.episodes.length) {
    select.innerHTML = '<option value="">No episodes yet</option>';
    select.disabled = true;
    return;
  }

  const episodes = sortedEpisodes(state);
  select.innerHTML = episodes.map((episode) => (
    `<option value="${episode.id}">E${esc(episode.number)}${episode.name ? ` — ${esc(episode.name)}` : ''}</option>`
  )).join('');
  select.disabled = false;

  const target = episodes.some((episode) => episode.id === selectedId)
    ? selectedId
    : episodes[episodes.length - 1].id;
  select.value = String(target);
}

function renderUploadEpisodeSelect() {
  fillEpisodeSelect($('upload-episode'), A.uploadEpisodeId);
}

function renderTaskSelect() {
  const select = $('score-task');
  if (!select) return;
  const episode = findEpisode(A.uploadEpisodeId);

  if (!episode) {
    select.innerHTML = '<option value="">No episode selected</option>';
    select.disabled = true;
    return;
  }

  select.innerHTML = [
    '<option value="">No task (general)</option>',
    ...episode.tasks.map((task) => (
      `<option value="${task.id}">${esc(task.title || 'Untitled task')}</option>`
    ))
  ].join('');
  select.disabled = false;
  select.value = A.selectedTaskId != null ? String(A.selectedTaskId) : '';
}

function renderSubjectControls() {
  document.querySelectorAll('input[name="subject-type"]').forEach((input) => {
    input.checked = input.value === A.subjectType;
  });

  const label = $('score-subject-label');
  if (label) label.textContent = A.subjectType === 'person' ? 'Contestant' : 'Team';

  const select = $('score-subject');
  if (!select) return;

  const options = A.subjectType === 'person'
    ? (A.state ? A.state.people : [])
    : (A.state ? A.state.teams : []);

  if (!options.length) {
    select.innerHTML = `<option value="">${A.subjectType === 'person' ? 'No contestants yet' : 'No teams yet'}</option>`;
    select.disabled = true;
    return;
  }

  select.innerHTML = options.map((item) => (
    `<option value="${item.id}">${esc(item.name || 'Unnamed')}</option>`
  )).join('');
  select.disabled = false;

  const desired = A.selectedSubject[A.subjectType];
  select.value = options.some((item) => item.id === desired)
    ? String(desired)
    : String(options[0].id);
}

function renderUploadHint() {
  const hint = $('upload-episode-hint');
  if (!hint) return;
  const episode = findEpisode(A.uploadEpisodeId);
  if (!episode) {
    hint.textContent = 'Create an episode first, then come back to score it.';
    return;
  }

  const existing = A.state
    ? A.state.scores.filter((score) => score.episodeId === episode.id).length
    : 0;
  const date = formatDate(episode.playedOn) || 'no date recorded';
  hint.textContent = `${episodeLabel(episode)} · ${date} · ${episode.tasks.length} ${episode.tasks.length === 1 ? 'task' : 'tasks'} · ${existing} existing ${existing === 1 ? 'score' : 'scores'}; only the tasks you stage are replaced.`;
}

function draftRow(row) {
  const tag = row.subjectType === 'person' ? 'Person' : 'Team';
  const task = row.taskTitle ? row.taskTitle : 'General (no task)';
  return `
    <li class="draft-row">
      <div class="draft-subject">
        <span class="badge badge--${tag.toLowerCase()}">${tag}</span>
        <span>
          <span>${esc(row.subjectName)}</span>
          <span class="draft-task">${esc(task)}</span>
        </span>
      </div>
      <span class="draft-points${row.points < 0 ? ' is-neg' : ''}">${formatPoints(row.points)}</span>
      <button type="button" class="row-remove" data-draft-remove="${row.key}" aria-label="Remove score for ${esc(row.subjectName)}">
        <span aria-hidden="true">×</span>
      </button>
    </li>
  `;
}

function renderDraft() {
  const list = $('draft-list');
  const count = $('draft-count');
  const total = A.draft.length;

  if (count) {
    count.textContent = total
      ? `${total} ${total === 1 ? 'row' : 'rows'} staged.`
      : 'No rows staged.';
  }

  if (!list) return;
  if (!total) {
    list.innerHTML = '<li class="draft-empty">No scores staged yet. Add a row above, then review the replacement.</li>';
    return;
  }
  list.innerHTML = A.draft.map(draftRow).join('');
}

/* ---------- render: episodes & tasks ---------- */

function renderEpisodes() {
  const list = $('episode-list');
  if (!list) return;

  if (!A.state || !A.state.episodes.length) {
    list.innerHTML = '<li class="empty-inline">No episodes yet. Create the first one above.</li>';
    return;
  }

  list.innerHTML = sortedEpisodes(A.state).map((episode) => {
    const date = formatDate(episode.playedOn);
    const editing = A.editingEpisodeId === episode.id;
    const tasks = episode.tasks.length
      ? episode.tasks.map((task) => `
          <li class="sub-item">
            <span>${esc(task.title || 'Untitled task')}</span>
            <button type="button" class="row-remove" data-action="delete-task" data-id="${task.id}"
                    aria-label="Delete task ${esc(task.title || 'Untitled task')}">
              <span aria-hidden="true">×</span>
            </button>
          </li>
        `).join('')
      : '<li class="sub-empty">No tasks yet.</li>';

    return `
      <li class="admin-item">
        <div class="admin-item__head">
          <span class="badge">E${esc(episode.number)}</span>
          <span class="admin-item__title">${esc(episode.name || 'Untitled episode')}</span>
          <span class="admin-item__meta">${date ? esc(date) : 'No date'}</span>
          <span class="admin-item__actions">
            <button type="button" class="btn btn--ghost btn--sm" data-action="edit-episode" data-id="${episode.id}"
                    aria-expanded="${editing ? 'true' : 'false'}">
              ${editing ? 'Editing…' : 'Edit'}
            </button>
            <button type="button" class="row-remove" data-action="delete-episode" data-id="${episode.id}"
                    aria-label="Delete episode ${episode.number}${episode.name ? `: ${esc(episode.name)}` : ''}">
              <span aria-hidden="true">×</span>
            </button>
          </span>
        </div>
        ${editing ? `
          <form class="inline-edit" data-edit-episode="${episode.id}" novalidate>
            <div class="form-grid">
              <div class="field">
                <label for="edit-episode-number-${episode.id}">Number</label>
                <input id="edit-episode-number-${episode.id}" name="number" type="number" min="0" step="1"
                       inputmode="numeric" required value="${esc(episode.number)}">
              </div>
              <div class="field">
                <label for="edit-episode-date-${episode.id}">Played on <span class="muted">(optional)</span></label>
                <input id="edit-episode-date-${episode.id}" name="playedOn" type="date" value="${esc(episode.playedOn || '')}">
              </div>
              <div class="field span-2">
                <label for="edit-episode-name-${episode.id}">Episode name</label>
                <input id="edit-episode-name-${episode.id}" name="name" type="text" maxlength="200" required
                       value="${esc(episode.name || '')}">
              </div>
            </div>
            <div class="form-actions">
              <button type="submit" class="btn btn--sm">Save episode</button>
              <button type="button" class="btn btn--ghost btn--sm" data-action="cancel-episode-edit">Cancel</button>
            </div>
          </form>
        ` : ''}
        <ul class="sub-list">
          ${tasks}
          <li>
            <form class="task-add" data-episode-id="${episode.id}">
              <label class="sr-only" for="new-task-${episode.id}">New task title for episode ${episode.number}</label>
              <input id="new-task-${episode.id}" name="title" type="text" maxlength="200" required
                     placeholder="New task title" value="${esc(A.taskDrafts.get(episode.id) || '')}">
              <button type="submit" class="btn btn--sm">Add</button>
            </form>
          </li>
        </ul>
      </li>
    `;
  }).join('');
}

/* ---------- render: people & teams ---------- */

function renderPeople() {
  const list = $('people-list');
  if (!list) return;

  if (!A.state || !A.state.people.length) {
    list.innerHTML = '<li class="empty-inline">No contestants yet. The first one goes a long way.</li>';
    return;
  }

  list.innerHTML = A.state.people.map((person) => {
    const name = person.name || 'Unnamed contestant';
    const editing = A.editingPersonId === person.id;
    return `
      <li class="admin-item admin-item--person">
        <div class="admin-item__head">
          ${avatarMarkup(name, person.photoUrl)}
          <div class="admin-item__main">
            <span class="admin-item__title">${esc(name)}</span>
            ${person.email
              ? `<a class="email-badge" href="mailto:${esc(person.email)}">${esc(person.email)}</a>`
              : '<span class="admin-item__meta">No email set</span>'}
          </div>
          <span class="admin-item__actions">
            <button type="button" class="row-remove" data-action="delete-person" data-id="${person.id}"
                    aria-label="Delete person ${esc(name)}">
              <span aria-hidden="true">×</span>
            </button>
          </span>
        </div>

        <div class="item-tools">
          <button type="button" class="btn btn--ghost btn--sm" data-action="upload-person-photo" data-id="${person.id}">
            ${person.photoUrl ? 'Change photo' : 'Add photo'}
          </button>
          ${person.photoUrl ? `<button type="button" class="btn btn--danger btn--sm" data-action="remove-person-photo" data-id="${person.id}">Remove photo</button>` : ''}
          <button type="button" class="btn btn--ghost btn--sm" data-action="edit-person" data-id="${person.id}" aria-expanded="${editing ? 'true' : 'false'}">
            ${editing ? 'Editing…' : 'Edit details'}
          </button>
          <input type="file" class="file-input" accept="image/jpeg,image/png,image/gif,image/webp"
                 data-photo-kind="person" data-id="${person.id}" hidden>
        </div>

        ${editing ? `
          <form class="inline-edit" data-edit-person="${person.id}" novalidate>
            <div class="form-grid">
              <div class="field">
                <label for="edit-person-name-${person.id}">Name</label>
                <input id="edit-person-name-${person.id}" name="name" type="text" maxlength="100" required value="${esc(name)}">
              </div>
              <div class="field">
                <label for="edit-person-email-${person.id}">Email <span class="muted">(optional)</span></label>
                <input id="edit-person-email-${person.id}" name="email" type="email" maxlength="254" placeholder="alex@taskmaster.tv" value="${esc(person.email || '')}">
              </div>
            </div>
            <div class="form-actions">
              <button type="submit" class="btn btn--sm">Save changes</button>
              <button type="button" class="btn btn--ghost btn--sm" data-action="cancel-person-edit">Cancel</button>
            </div>
          </form>
        ` : ''}
      </li>
    `;
  }).join('');
}

function renderTeams() {
  const list = $('teams-list');
  if (!list) return;

  if (!A.state || !A.state.teams.length) {
    list.innerHTML = '<li class="empty-inline">No teams yet. Team scores will count for every member.</li>';
    return;
  }

  list.innerHTML = A.state.teams.map((team, index) => {
    const name = team.name || 'Unnamed team';
    const members = membersOfTeam(team);
    const editing = A.editingTeamId === team.id;
    const color = ['#e0b04a', '#d7443e', '#b9895f', '#9a9a9a'][index % 4];
    const memberPills = members.length
      ? `<ul class="member-pills">${members.map((person) => `
          <li class="member-pill">
            ${avatarMarkup(person.name, person.photoUrl)}
            <span>${esc(person.name || 'Unnamed contestant')}</span>
          </li>
        `).join('')}</ul>`
      : '<p class="admin-item__meta">No members assigned</p>';

    const memberChoices = A.state.people.map((person) => `
      <label class="check">
        <input type="checkbox" name="edit-team-member" value="${person.id}"${A.editTeamMembers.has(person.id) ? ' checked' : ''}>
        <span title="${esc(person.name || 'Unnamed')}">${esc(person.name || 'Unnamed')}</span>
      </label>
    `).join('');

    return `
      <li class="admin-item admin-item--team">
        <div class="admin-item__head">
          ${avatarMarkup(name, team.photoUrl, { team: true, color })}
          <div class="admin-item__main">
            <span class="admin-item__title">${esc(name)}</span>
            <span class="admin-item__meta">${members.length} ${members.length === 1 ? 'member' : 'members'}</span>
          </div>
          <span class="admin-item__actions">
            <button type="button" class="row-remove" data-action="delete-team" data-id="${team.id}"
                    aria-label="Delete team ${esc(name)}">
              <span aria-hidden="true">×</span>
            </button>
          </span>
        </div>

        ${memberPills}

        <div class="item-tools">
          <button type="button" class="btn btn--ghost btn--sm" data-action="upload-team-photo" data-id="${team.id}">
            ${team.photoUrl ? 'Change photo' : 'Add photo'}
          </button>
          ${team.photoUrl ? `<button type="button" class="btn btn--danger btn--sm" data-action="remove-team-photo" data-id="${team.id}">Remove photo</button>` : ''}
          <button type="button" class="btn btn--ghost btn--sm" data-action="edit-team" data-id="${team.id}" aria-expanded="${editing ? 'true' : 'false'}">
            ${editing ? 'Editing…' : 'Edit team'}
          </button>
          <input type="file" class="file-input" accept="image/jpeg,image/png,image/gif,image/webp"
                 data-photo-kind="team" data-id="${team.id}" hidden>
        </div>

        ${editing ? `
          <form class="inline-edit" data-edit-team="${team.id}" novalidate>
            <div class="field">
              <label for="edit-team-name-${team.id}">Team name</label>
              <input id="edit-team-name-${team.id}" name="name" type="text" maxlength="100" required value="${esc(name)}">
            </div>
            <fieldset class="subject-field">
              <legend>Members</legend>
              <div class="check-grid">${memberChoices || '<p class="check-note">Add contestants first.</p>'}</div>
            </fieldset>
            <div class="form-actions">
              <button type="submit" class="btn btn--sm">Save team</button>
              <button type="button" class="btn btn--ghost btn--sm" data-action="cancel-team-edit">Cancel</button>
            </div>
          </form>
        ` : ''}
      </li>
    `;
  }).join('');
}

function membersOfTeam(team) {
  if (!A.state || !team) return [];
  return team.memberIds.map((id) => personById(id)).filter(Boolean);
}

function renderTeamMembers() {
  const host = $('team-members');
  if (!host) return;

  const state = A.state;
  const signature = state ? state.people.map((person) => person.id).join(',') : '';

  if (host.dataset.built === '1' && signature === A.peopleSignature) return;

  if (!state || !state.people.length) {
    host.innerHTML = '<p class="check-note">Add contestants before creating a team.</p>';
  } else {
    host.innerHTML = state.people.map((person) => `
      <label class="check">
        <input type="checkbox" name="team-member" value="${person.id}"${A.teamChecked.has(person.id) ? ' checked' : ''}>
        <span title="${esc(person.name || 'Unnamed')}">${esc(person.name || 'Unnamed')}</span>
      </label>
    `).join('');
  }

  A.peopleSignature = signature;
  host.dataset.built = '1';
}

/* ---------- render: ledger ---------- */

function scoreSubject(score) {
  if (score.personId != null) {
    const person = personById(score.personId);
    return { type: 'person', name: person && person.name ? person.name : 'Unknown contestant' };
  }
  if (score.teamId != null) {
    const team = teamById(score.teamId);
    return { type: 'team', name: team && team.name ? team.name : 'Unknown team' };
  }
  return { type: 'none', name: 'Unknown subject' };
}

function scoreTaskTitle(score) {
  if (score.taskId == null) return 'General (no task)';
  const episode = findEpisode(score.episodeId);
  const task = episode ? episode.tasks.find((entry) => entry.id === score.taskId) : null;
  return task && task.title ? task.title : 'Removed task';
}

function renderLedgerEpisodeSelect() {
  fillEpisodeSelect($('ledger-episode'), A.ledgerEpisodeId);
}

function renderLedger() {
  const list = $('ledger-list');
  const count = $('ledger-count');
  if (!list) return;

  const episode = findEpisode(A.ledgerEpisodeId);
  if (!episode) {
    if (count) count.textContent = 'No episode selected.';
    list.innerHTML = '<p class="empty-inline">No episodes yet.</p>';
    return;
  }

  const scores = A.state
    ? A.state.scores.filter((score) => score.episodeId === episode.id)
    : [];

  if (count) {
    count.textContent = `${scores.length} ${scores.length === 1 ? 'score' : 'scores'} for ${episodeLabel(episode)}.`;
  }

  if (!scores.length) {
    list.innerHTML = '<p class="empty-inline">No scores recorded for this episode.</p>';
    return;
  }

  const taskOrder = new Map(episode.tasks.map((task, index) => [task.id, index]));
  const sorted = [...scores].sort((a, b) => {
    const aTask = a.taskId == null ? -1 : (taskOrder.has(a.taskId) ? taskOrder.get(a.taskId) : 999);
    const bTask = b.taskId == null ? -1 : (taskOrder.has(b.taskId) ? taskOrder.get(b.taskId) : 999);
    if (aTask !== bTask) return aTask - bTask;
    return scoreSubject(a).name.localeCompare(scoreSubject(b).name);
  });

  list.innerHTML = `<ol class="ledger-list">${sorted.map((score) => {
    const subject = scoreSubject(score);
    const tag = subject.type === 'person' ? 'Person' : 'Team';
    return `
      <li class="ledger-row">
        <span class="badge badge--${subject.type}">${tag}</span>
        <div class="ledger-subject">
          <span>${esc(subject.name)}</span>
          <span class="ledger-task">${esc(scoreTaskTitle(score))}</span>
        </div>
        <span class="ledger-points${score.points < 0 ? ' is-neg' : ''}">${formatPoints(score.points)}</span>
        <button type="button" class="row-remove" data-action="delete-score" data-id="${score.id}"
                aria-label="Delete score for ${esc(subject.name)}">
          <span aria-hidden="true">×</span>
        </button>
      </li>
    `;
  }).join('')}</ol>`;
}

/* ---------- render: CSV result ---------- */

function renderCsvResult(result) {
  const host = $('csv-result');
  if (!host) return;

  if (!result) {
    host.hidden = true;
    host.innerHTML = '';
    return;
  }

  const skipped = Array.isArray(result.skipped) ? result.skipped : [];
  const created = num(result.created);

  host.setAttribute('aria-live', 'polite');
  host.innerHTML = `
    <h3>${created} ${created === 1 ? 'score' : 'scores'} imported.</h3>
    ${skipped.length
      ? `<p>${skipped.length} ${skipped.length === 1 ? 'line was' : 'lines were'} skipped:</p>
         <ul class="skipped">
           ${skipped.map((entry) => `<li>Line <b>${num(entry.line)}</b> — ${esc(entry.reason || 'could not be imported')}</li>`).join('')}
         </ul>`
      : '<p>No lines skipped.</p>'}
  `;
  host.hidden = false;
}

/* ---------- render: everything ---------- */

function renderAll() {
  renderUploadEpisodeSelect();
  renderTaskSelect();
  renderSubjectControls();
  renderDraft();
  renderUploadHint();
  renderEpisodes();
  renderPeople();
  renderTeams();
  renderTeamMembers();
  renderLedgerEpisodeSelect();
  renderLedger();
  renderCsvResult(A.csvResult);
  updateControls();
}

/* ---------- auth screens ---------- */

function showLoginError(message) {
  const node = $('login-error');
  if (!node) return;
  node.textContent = message || '';
  node.hidden = !message;
}

function showLogin(message) {
  A.authed = false;
  const boot = $('admin-boot');
  const consoleView = $('console-view');
  const loginView = $('login-view');
  if (boot) boot.hidden = true;
  if (consoleView) consoleView.hidden = true;
  if (loginView) loginView.hidden = false;
  showLoginError(message || '');
  setResetOpen(false);

  const input = $('password');
  if (input) {
    input.value = '';
    input.focus();
  }
}

async function enterConsole() {
  A.authed = true;
  const boot = $('admin-boot');
  const loginView = $('login-view');
  const consoleView = $('console-view');
  if (boot) boot.hidden = true;
  if (loginView) loginView.hidden = true;
  if (consoleView) consoleView.hidden = false;
  showBanner('');
  clearFormErrors();

  updatePasswordStatus();

  try {
    await refreshState();
  } catch (error) {
    showBanner(`Could not load the current data. ${error.message}`);
    toast('Could not load the current data.', 'error');
    updateControls();
  }

  loadUmamiSettings();
  loadAdminTools();
}

function handleSessionLost() {
  A.authed = false;
  showLogin('Your session expired. Sign in again.');
  toast('Session expired — sign in to continue.', 'error');
}

/* ---------- confirmation dialog ---------- */

function confirmAction({ title, message, confirmLabel = 'Confirm' }) {
  return new Promise((resolve) => {
    const dialog = $('confirm-dialog');
    const titleNode = $('confirm-title');
    const messageNode = $('confirm-message');
    const okButton = $('confirm-ok');
    if (!dialog || !titleNode || !messageNode || !okButton) {
      resolve(false);
      return;
    }

    titleNode.textContent = title;
    messageNode.textContent = message;
    okButton.textContent = confirmLabel;
    okButton.className = 'btn btn--danger-solid';

    if (dialog.open) dialog.close('cancel');
    dialog.returnValue = '';

    const onClose = () => {
      dialog.removeEventListener('close', onClose);
      resolve(dialog.returnValue === 'confirm');
    };

    dialog.addEventListener('close', onClose);
    dialog.showModal();
  });
}

/* ---------- score upload actions ---------- */

async function onUploadEpisodeChange() {
  const select = $('upload-episode');
  if (!select) return;

  const next = select.value ? Number(select.value) : null;
  if (next === A.uploadEpisodeId) return;

  if (A.draft.length) {
    const current = findEpisode(A.uploadEpisodeId);
    const count = A.draft.length;
    const confirmed = await confirmAction({
      title: 'Discard staged rows?',
      message: `Changing episode will discard ${count} unsaved ${count === 1 ? 'row' : 'rows'} for ${episodeLabel(current)}.`,
      confirmLabel: 'Discard rows'
    });
    if (!confirmed) {
      select.value = A.uploadEpisodeId != null ? String(A.uploadEpisodeId) : '';
      return;
    }
    A.draft = [];
  }

  A.uploadEpisodeId = next;
  A.selectedTaskId = null;
  setError('upload-error', '');
  renderTaskSelect();
  renderSubjectControls();
  renderDraft();
  renderUploadHint();
  updateControls();
}

function addDraftRow() {
  setError('upload-error', '');

  if (!A.state) {
    report('upload-error', new Error('Data has not loaded yet. Use “Refresh data”.'));
    return;
  }

  const episode = findEpisode(A.uploadEpisodeId);
  if (!episode) {
    setError('upload-error', 'Create and choose an episode first.');
    return;
  }

  const taskSelect = $('score-task');
  const taskId = taskSelect && taskSelect.value ? Number(taskSelect.value) : null;
  if (taskId != null && !episode.tasks.some((task) => task.id === taskId)) {
    setError('upload-error', 'That task no longer belongs to this episode. Choose another.');
    return;
  }

  const subjectSelect = $('score-subject');
  const subjectId = subjectSelect && subjectSelect.value ? Number(subjectSelect.value) : null;
  const pool = A.subjectType === 'person' ? A.state.people : A.state.teams;
  const subject = pool.find((entry) => entry.id === subjectId);

  if (!subject) {
    setError('upload-error', A.subjectType === 'person' ? 'Choose a contestant.' : 'Choose a team.');
    if (subjectSelect) subjectSelect.focus();
    return;
  }

  const pointsInput = $('score-points');
  const rawPoints = pointsInput ? pointsInput.value.trim() : '';
  const points = Number(rawPoints);
  if (rawPoints === '' || !Number.isInteger(points)) {
    setError('upload-error', 'Points must be a whole number. Negative points are allowed.');
    if (pointsInput) pointsInput.focus();
    return;
  }

  const task = taskId != null ? episode.tasks.find((entry) => entry.id === taskId) : null;
  const next = {
    key: ++A.draftSeq,
    episodeId: episode.id,
    taskId,
    personId: A.subjectType === 'person' ? subject.id : null,
    teamId: A.subjectType === 'team' ? subject.id : null,
    points,
    subjectType: A.subjectType,
    subjectName: subject.name || 'Unnamed',
    taskTitle: task ? task.title : null
  };

  const duplicateIndex = A.draft.findIndex((row) =>
    row.episodeId === next.episodeId &&
    row.taskId === next.taskId &&
    row.personId === next.personId &&
    row.teamId === next.teamId
  );
  if (duplicateIndex >= 0) {
    next.key = A.draft[duplicateIndex].key;
    A.draft[duplicateIndex] = next;
    toast('Updated the staged score for this task and subject instead of adding a duplicate.', 'info');
  } else {
    A.draft.push(next);
  }

  renderDraft();
  updateControls();
}

async function saveEpisodeScores() {
  if (!A.state || !A.draft.length || A.uploadEpisodeId == null) return;

  const episode = findEpisode(A.uploadEpisodeId);
  if (!episode) return;

  const count = A.draft.length;
  const stagedTasks = new Set(
    A.draft.filter((row) => row.taskId != null).map((row) => row.taskId)
  ).size;
  const stagedGeneral = A.draft.some((row) => row.taskId == null);
  const scopes = [
    stagedTasks
      ? (stagedTasks === 1 ? 'one task' : `${stagedTasks} tasks`)
      : '',
    stagedGeneral ? 'the episode-level scores' : ''
  ].filter(Boolean).join(' and ');
  const confirmed = await confirmAction({
    title: `Replace staged scores for Episode ${episode.number}?`,
    message: `This replaces the scores for ${scopes} in ${episodeLabel(episode)} and writes ${count} staged ${count === 1 ? 'score' : 'scores'}. Each task and subject is written once — re-adding the same pair replaces the earlier staged points rather than doubling them. Every other task in the episode keeps its scores. It cannot be undone.`,
    confirmLabel: 'Replace scores'
  });
  if (!confirmed) return;

  const button = $('save-scores');
  setBusy(button, true);
  setError('upload-error', '');

  try {
    await adminRequest('/api/admin/scores/replace-episode', {
      method: 'POST',
      body: {
        episodeId: episode.id,
        entries: A.draft.map((row) => ({
          episodeId: row.episodeId,
          taskId: row.taskId,
          personId: row.personId,
          teamId: row.teamId,
          points: row.points
        }))
      }
    });

    A.draft = [];
    renderDraft();
    showUndoAffordance(`Replaced Episode ${episode.number} with ${count} ${count === 1 ? 'score' : 'scores'}.`);
    await refreshAfterMutation('Score replacement');
  } catch (error) {
    report('upload-error', error);
  } finally {
    setBusy(button, false);
    updateControls();
  }
}

async function discardDraft() {
  if (!A.draft.length) return;
  const count = A.draft.length;
  const confirmed = await confirmAction({
    title: 'Discard staged rows?',
    message: `${count} unsaved ${count === 1 ? 'row' : 'rows'} will be removed. Nothing has been written to the server.`,
    confirmLabel: 'Discard rows'
  });
  if (!confirmed) return;
  A.draft = [];
  renderDraft();
  updateControls();
}

/* ---------- CSV actions ---------- */

async function importCsv() {
  setError('csv-error', '');
  const input = $('csv-input');
  if (!input) return;

  const csv = input.value;
  if (!csv.trim()) {
    setError('csv-error', 'Paste some CSV first, or use “Insert example”.');
    input.focus();
    return;
  }

  const button = $('csv-submit');
  setBusy(button, true);

  try {
    const result = await adminRequest('/api/admin/scores/import', {
      method: 'POST',
      body: { csv }
    });

    const created = num(result && result.created);
    const skipped = result && Array.isArray(result.skipped) ? result.skipped : [];
    A.csvResult = { created, skipped };

    input.value = '';
    renderCsvResult(A.csvResult);
    const skippedNote = skipped.length
      ? `, ${skipped.length} ${skipped.length === 1 ? 'line' : 'lines'} skipped`
      : '';
    if (created > 0) {
      toast(`${created} ${created === 1 ? 'score' : 'scores'} imported${skippedNote}.`, 'success');
    } else {
      toast(`No scores imported${skippedNote}. Check the report below.`, 'error');
    }
    await refreshAfterMutation('CSV import');
  } catch (error) {
    report('csv-error', error);
  } finally {
    setBusy(button, false);
    updateControls();
  }
}

function loadCsvFile(file) {
  if (!file) return;
  setError('csv-error', '');

  const name = String(file.name || '').toLowerCase();
  const type = String(file.type || '').toLowerCase();
  if (!name.endsWith('.csv') && type !== 'text/csv' && type !== 'application/vnd.ms-excel') {
    setError('csv-error', 'Choose a .csv file.');
    return;
  }
  if (file.size > 2 * 1024 * 1024) {
    setError('csv-error', 'That CSV file is larger than 2 MB.');
    return;
  }

  const input = $('csv-input');
  if (!input) return;

  const reader = new FileReader();
  reader.onload = () => {
    input.value = String(reader.result || '');
    A.csvResult = null;
    renderCsvResult(null);
    setError('csv-error', '');
    toast(`${file.name || 'CSV file'} loaded into the preview box. Nothing imported yet.`, 'info');
    input.focus();
  };
  reader.onerror = () => {
    setError('csv-error', 'That file could not be read.');
  };
  reader.readAsText(file);
}

function bindCsvDropZone(node) {
  if (!node) return;

  const highlight = (event) => {
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = 'copy';
    node.classList.add('is-dragover');
  };
  const clearHighlight = () => node.classList.remove('is-dragover');

  node.addEventListener('dragenter', highlight);
  node.addEventListener('dragover', highlight);
  node.addEventListener('dragleave', clearHighlight);
  node.addEventListener('drop', (event) => {
    event.preventDefault();
    clearHighlight();
    const files = event.dataTransfer && event.dataTransfer.files;
    if (files && files.length) loadCsvFile(files[0]);
  });
}

async function insertCsvExample() {
  const input = $('csv-input');
  if (!input) return;

  if (input.value.trim()) {
    const confirmed = await confirmAction({
      title: 'Replace the CSV text?',
      message: 'This replaces what you have typed with a ready-made example.',
      confirmLabel: 'Insert example'
    });
    if (!confirmed) return;
  }

  const state = A.state || normalizeState({});
  const episodes = sortedEpisodes(state);
  const episodeNumber = episodes.length ? episodes[0].number : 1;
  const first = state.people[0] ? state.people[0].name : 'Alice';
  const second = state.people[1] ? state.people[1].name : 'Bob';

  input.value = [
    'person,episode,points',
    `${csvField(first)},${episodeNumber},5`,
    `${csvField(second)},${episodeNumber},3`,
    `${csvField(first)},${episodeNumber},2`
  ].join('\n');
  input.focus();
}

/* ---------- episode + task actions ---------- */

async function createEpisode(event) {
  event.preventDefault();
  setError('episodes-error', '');

  const nameInput = $('ep-name');
  const numberInput = $('ep-number');
  const dateInput = $('ep-date');
  const name = nameInput ? nameInput.value.trim() : '';

  if (!name) {
    setError('episodes-error', 'Give the episode a name.');
    if (nameInput) nameInput.focus();
    return;
  }

  let number = A.state && A.state.episodes.length
    ? Math.max(0, ...A.state.episodes.map((episode) => episode.number)) + 1
    : 1;
  const rawNumber = numberInput ? numberInput.value.trim() : '';
  if (rawNumber !== '') {
    const parsed = Number(rawNumber);
    if (!Number.isInteger(parsed) || parsed < 0) {
      setError('episodes-error', 'Episode number must be a whole number, 0 or higher.');
      if (numberInput) numberInput.focus();
      return;
    }
    number = parsed;
  }

  const body = {
    number,
    name,
    playedOn: dateInput && dateInput.value ? dateInput.value : null
  };

  const button = $('episode-submit');
  setBusy(button, true);

  try {
    await adminRequest('/api/admin/episodes', { method: 'POST', body });
    if (nameInput) nameInput.value = '';
    if (numberInput) numberInput.value = '';
    if (dateInput) dateInput.value = '';
    toast('Episode created.', 'success');
    await refreshAfterMutation('Episode');
    if (nameInput) nameInput.focus();
  } catch (error) {
    report('episodes-error', error);
  } finally {
    setBusy(button, false);
    updateControls();
  }
}

async function addTask(form) {
  const input = form.querySelector('input[name="title"]');
  const button = form.querySelector('button[type="submit"]');
  if (!input) return;

  const title = input.value.trim();
  if (!title) {
    input.focus();
    return;
  }

  const episodeId = Number(form.dataset.episodeId);
  setBusy(button, true);

  try {
    await adminRequest('/api/admin/tasks', { method: 'POST', body: { episodeId, title } });
    input.value = '';
    A.taskDrafts.delete(episodeId);
    toast('Task added.', 'success');
    A.lastFocusTaskEpisode = episodeId;
    await refreshAfterMutation('Task');
    if (A.lastFocusTaskEpisode === episodeId) {
      const fresh = document.querySelector(`form.task-add[data-episode-id="${episodeId}"] input`);
      if (fresh) fresh.focus();
      A.lastFocusTaskEpisode = null;
    }
  } catch (error) {
    toast(error.message, 'error');
    input.focus();
  } finally {
    setBusy(button, false);
  }
}

function beginEpisodeEdit(id) {
  A.editingEpisodeId = A.editingEpisodeId === id ? null : id;
  renderEpisodes();
  if (A.editingEpisodeId) {
    requestAnimationFrame(() => {
      const input = $(`edit-episode-name-${id}`);
      if (input) {
        input.focus();
        input.select();
      }
    });
  }
}

function cancelEpisodeEdit() {
  A.editingEpisodeId = null;
  renderEpisodes();
}

async function saveEpisodeEdit(form, id) {
  const numberInput = form.querySelector('input[name="number"]');
  const nameInput = form.querySelector('input[name="name"]');
  const dateInput = form.querySelector('input[name="playedOn"]');
  const rawNumber = numberInput ? numberInput.value.trim() : '';
  const name = nameInput ? nameInput.value.trim() : '';
  const playedOn = dateInput && dateInput.value ? dateInput.value : null;

  const number = Number(rawNumber);
  if (rawNumber === '' || !Number.isInteger(number) || number < 0) {
    toast('Episode number must be a whole number, 0 or higher.', 'error');
    if (numberInput) numberInput.focus();
    return;
  }
  if (!name) {
    toast('Give the episode a name.', 'error');
    if (nameInput) nameInput.focus();
    return;
  }

  const button = form.querySelector('button[type="submit"]');
  setBusy(button, true);
  try {
    await adminRequest(`/api/admin/episodes/${id}`, {
      method: 'PATCH',
      body: { number, name, playedOn }
    });
    A.editingEpisodeId = null;
    toast('Episode updated.', 'success');
    await refreshAfterMutation('Episode update');
  } catch (error) {
    toast(error.message, 'error');
  } finally {
    setBusy(button, false);
  }
}

async function deleteEpisode(id, button) {
  const episode = findEpisode(id);
  const label = episodeLabel(episode);
  let extra = '';
  if (A.draft.length && A.uploadEpisodeId === id) {
    extra = ` ${A.draft.length} staged ${A.draft.length === 1 ? 'row' : 'rows'} for this episode will also be discarded.`;
  }

  const confirmed = await confirmAction({
    title: 'Delete this episode?',
    message: `Deleting ${label} also deletes its tasks and every score recorded for it.${extra} This cannot be undone.`,
    confirmLabel: 'Delete episode'
  });
  if (!confirmed) return;

  setBusy(button, true);
  try {
    await adminRequest(`/api/admin/episodes/${id}`, { method: 'DELETE' });
    if (A.uploadEpisodeId === id) {
      A.draft = [];
      A.uploadEpisodeId = null;
      A.selectedTaskId = null;
    }
    if (A.ledgerEpisodeId === id) A.ledgerEpisodeId = null;
    if (A.editingEpisodeId === id) A.editingEpisodeId = null;
    toast('Episode deleted.', 'success');
    await refreshAfterMutation('Episode deletion');
  } catch (error) {
    toast(error.message, 'error');
  } finally {
    setBusy(button, false);
  }
}

async function deleteTask(id, button) {
  let extra = '';
  const staged = A.draft.filter((row) => row.taskId === id).length;
  if (staged) extra = ` ${staged} staged ${staged === 1 ? 'row uses' : 'rows use'} this task and will be discarded.`;

  const confirmed = await confirmAction({
    title: 'Delete this task?',
    message: `Scores attached to the task will be removed with it.${extra} This cannot be undone.`,
    confirmLabel: 'Delete task'
  });
  if (!confirmed) return;

  setBusy(button, true);
  try {
    await adminRequest(`/api/admin/tasks/${id}`, { method: 'DELETE' });
    if (staged) {
      A.draft = A.draft.filter((row) => row.taskId !== id);
      renderDraft();
    }
    toast('Task deleted.', 'success');
    await refreshAfterMutation('Task deletion');
  } catch (error) {
    toast(error.message, 'error');
  } finally {
    setBusy(button, false);
  }
}

/* ---------- people + teams actions ---------- */

async function createPerson(event) {
  event.preventDefault();
  setError('people-error', '');

  const input = $('person-name');
  const emailInput = $('person-email');
  const name = input ? input.value.trim() : '';
  const email = emailInput ? emailInput.value.trim() : '';
  if (!name) {
    setError('people-error', 'Give the contestant a name.');
    if (input) input.focus();
    return;
  }
  if (email && !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) {
    setError('people-error', 'That email address does not look right.');
    if (emailInput) emailInput.focus();
    return;
  }

  const button = $('person-submit');
  setBusy(button, true);

  try {
    await adminRequest('/api/admin/people', { method: 'POST', body: { name, email } });
    if (input) input.value = '';
    if (emailInput) emailInput.value = '';
    toast('Person added.', 'success');
    await refreshAfterMutation('New person');
    if (input) input.focus();
  } catch (error) {
    report('people-error', error);
  } finally {
    setBusy(button, false);
    updateControls();
  }
}

async function createTeam(event) {
  event.preventDefault();
  setError('teams-error', '');

  const input = $('team-name');
  const name = input ? input.value.trim() : '';
  if (!name) {
    setError('teams-error', 'Give the team a name.');
    if (input) input.focus();
    return;
  }

  const memberIds = [...A.teamChecked];
  const button = $('team-submit');
  setBusy(button, true);

  try {
    await adminRequest('/api/admin/teams', {
      method: 'POST',
      body: { name, memberIds }
    });
    if (input) input.value = '';
    A.teamChecked.clear();
    const host = $('team-members');
    if (host) host.querySelectorAll('input[type="checkbox"]').forEach((box) => { box.checked = false; });
    toast('Team added.', 'success');
    await refreshAfterMutation('New team');
    if (input) input.focus();
  } catch (error) {
    report('teams-error', error);
  } finally {
    setBusy(button, false);
    updateControls();
  }
}

function resourceForKind(kind) {
  return kind === 'team' ? 'teams' : 'people';
}

function photoButton(kind, id) {
  return document.querySelector(`[data-action="upload-${kind}-photo"][data-id="${id}"]`);
}

async function uploadPhoto(kind, id, file) {
  if (!file) return;

  if (!PHOTO_TYPES.includes(file.type)) {
    toast('Choose a JPEG, PNG, GIF or WebP image.', 'error');
    return;
  }
  if (file.size > MAX_PHOTO_BYTES) {
    toast('That image is larger than 2 MB. Pick a smaller one.', 'error');
    return;
  }

  const button = photoButton(kind, id);
  setBusy(button, true);
  const form = new FormData();
  form.append('photo', file, file.name || 'photo');

  try {
    await adminRequest(`/api/admin/${resourceForKind(kind)}/${id}/photo`, {
      method: 'POST',
      body: form
    });
    A.photoVersion += 1;
    toast('Photo updated.', 'success');
    await refreshAfterMutation('Photo');
  } catch (error) {
    toast(error.message, 'error');
  } finally {
    setBusy(button, false);
  }
}

async function removePhoto(kind, id, label) {
  const what = kind === 'team' ? 'team' : 'person';
  const confirmed = await confirmAction({
    title: 'Remove this photo?',
    message: `The ${what}${label ? ` ${label}` : ''} will fall back to initials. The record and its points are untouched.`,
    confirmLabel: 'Remove photo'
  });
  if (!confirmed) return;

  const button = document.querySelector(`[data-action="remove-${kind}-photo"][data-id="${id}"]`);
  setBusy(button, true);
  try {
    await adminRequest(`/api/admin/${resourceForKind(kind)}/${id}/photo`, { method: 'DELETE' });
    A.photoVersion += 1;
    toast('Photo removed.', 'success');
    await refreshAfterMutation('Photo removal');
  } catch (error) {
    toast(error.message, 'error');
  } finally {
    setBusy(button, false);
  }
}

function beginPersonEdit(id) {
  A.editingPersonId = A.editingPersonId === id ? null : id;
  A.editingTeamId = null;
  renderPeople();
  renderTeams();
  if (A.editingPersonId) {
    requestAnimationFrame(() => {
      const input = $(`edit-person-name-${id}`);
      if (input) {
        input.focus();
        input.select();
      }
    });
  }
}

function beginTeamEdit(id) {
  const team = teamById(id);
  A.editingPersonId = null;
  A.editingTeamId = A.editingTeamId === id ? null : id;
  A.editTeamMembers = team && A.editingTeamId ? new Set(team.memberIds) : new Set();
  renderPeople();
  renderTeams();
  if (A.editingTeamId) {
    requestAnimationFrame(() => {
      const input = $(`edit-team-name-${id}`);
      if (input) {
        input.focus();
        input.select();
      }
    });
  }
}

function cancelEdits() {
  A.editingPersonId = null;
  A.editingTeamId = null;
  A.editTeamMembers = new Set();
  renderPeople();
  renderTeams();
}

async function savePersonEdit(form, id) {
  const nameInput = form.querySelector('input[name="name"]');
  const emailInput = form.querySelector('input[name="email"]');
  const name = nameInput ? nameInput.value.trim() : '';
  const email = emailInput ? emailInput.value.trim() : '';

  if (!name) {
    toast('Give the contestant a name.', 'error');
    if (nameInput) nameInput.focus();
    return;
  }
  if (email && !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) {
    toast('That email address does not look right.', 'error');
    if (emailInput) emailInput.focus();
    return;
  }

  const button = form.querySelector('button[type="submit"]');
  setBusy(button, true);
  try {
    await adminRequest(`/api/admin/people/${id}`, {
      method: 'PUT',
      body: { name, email }
    });
    A.editingPersonId = null;
    toast('Person updated.', 'success');
    await refreshAfterMutation('Person update');
  } catch (error) {
    toast(error.message, 'error');
  } finally {
    setBusy(button, false);
  }
}

async function saveTeamEdit(form, id) {
  const nameInput = form.querySelector('input[name="name"]');
  const name = nameInput ? nameInput.value.trim() : '';
  if (!name) {
    toast('Give the team a name.', 'error');
    if (nameInput) nameInput.focus();
    return;
  }

  const memberIds = [...form.querySelectorAll('input[name="edit-team-member"]:checked')]
    .map((input) => Number(input.value));

  const button = form.querySelector('button[type="submit"]');
  setBusy(button, true);
  try {
    await adminRequest(`/api/admin/teams/${id}`, {
      method: 'PUT',
      body: { name, memberIds }
    });
    A.editingTeamId = null;
    A.editTeamMembers = new Set();
    toast('Team updated.', 'success');
    await refreshAfterMutation('Team update');
  } catch (error) {
    toast(error.message, 'error');
  } finally {
    setBusy(button, false);
  }
}

async function deletePerson(id, button) {
  const person = personById(id);
  const name = person && person.name ? person.name : 'this person';
  const staged = A.draft.filter((row) => row.personId === id).length;
  let extra = '';
  if (staged) extra = ` ${staged} staged ${staged === 1 ? 'row' : 'rows'} will be discarded.`;

  const confirmed = await confirmAction({
    title: 'Delete this person?',
    message: `Deleting ${name} also deletes their scores and team memberships.${extra} This cannot be undone.`,
    confirmLabel: 'Delete person'
  });
  if (!confirmed) return;

  setBusy(button, true);
  try {
    await adminRequest(`/api/admin/people/${id}`, { method: 'DELETE' });
    if (staged) {
      A.draft = A.draft.filter((row) => row.personId !== id);
      renderDraft();
    }
    toast('Person deleted.', 'success');
    await refreshAfterMutation('Person deletion');
  } catch (error) {
    toast(error.message, 'error');
  } finally {
    setBusy(button, false);
  }
}

async function deleteTeam(id, button) {
  const team = teamById(id);
  const name = team && team.name ? team.name : 'this team';
  const staged = A.draft.filter((row) => row.teamId === id).length;
  let extra = '';
  if (staged) extra = ` ${staged} staged ${staged === 1 ? 'row' : 'rows'} will be discarded.`;

  const confirmed = await confirmAction({
    title: 'Delete this team?',
    message: `Deleting ${name} also deletes every score awarded to the team.${extra} This cannot be undone.`,
    confirmLabel: 'Delete team'
  });
  if (!confirmed) return;

  setBusy(button, true);
  try {
    await adminRequest(`/api/admin/teams/${id}`, { method: 'DELETE' });
    if (staged) {
      A.draft = A.draft.filter((row) => row.teamId !== id);
      renderDraft();
    }
    toast('Team deleted.', 'success');
    await refreshAfterMutation('Team deletion');
  } catch (error) {
    toast(error.message, 'error');
  } finally {
    setBusy(button, false);
  }
}

async function deleteScore(id, button) {
  setBusy(button, true);
  try {
    await adminRequest(`/api/admin/scores/${id}`, { method: 'DELETE' });
    toast('Score removed.', 'success');
    await refreshAfterMutation('Score deletion');
  } catch (error) {
    toast(error.message, 'error');
  } finally {
    setBusy(button, false);
  }
}

/* ---------- auth actions ---------- */

async function login(event) {
  event.preventDefault();
  showLoginError('');

  const input = $('password');
  if (!input) return;
  const password = input.value;

  if (!password) {
    showLoginError('Enter the admin password.');
    input.focus();
    return;
  }

  const button = $('login-btn');
  setBusy(button, true);

  try {
    const result = await api('/api/admin/login', {
      method: 'POST',
      body: { password }
    });

    if (result.ok) {
      input.value = '';
      await enterConsole();
      toast('Signed in.', 'success');
      const heading = document.querySelector('#console-view h1');
      if (heading) {
        heading.setAttribute('tabindex', '-1');
        heading.focus();
      }
    } else if (result.status === 401) {
      showLoginError(result.data && result.data.error ? result.data.error : 'That password did not work.');
      input.focus();
      input.select();
    } else if (result.status === 429) {
      showLoginError('Too many attempts. Wait a few minutes and try again.');
    } else {
      const message = result.data && result.data.error
        ? result.data.error
        : `Sign in failed (${result.status}).`;
      showLoginError(message);
    }
  } catch (error) {
    showLoginError(error.message);
  } finally {
    setBusy(button, false);
  }
}

async function logout() {
  const button = $('logout-btn');
  setBusy(button, true);
  try {
    await api('/api/admin/logout', { method: 'POST' });
  } catch (error) {
    /* The local session ends either way. */
  } finally {
    setBusy(button, false);
    showLogin('');
    toast('Signed out.', 'success');
  }
}

/* ---------- login password reset ---------- */

function setResetOpen(open) {
  const form = $('reset-form');
  const loginForm = $('login-form');
  const toggle = $('reset-toggle');
  const cancel = $('reset-cancel');
  if (!form || !loginForm) return;

  form.hidden = !open;
  loginForm.hidden = open;
  if (toggle) {
    toggle.setAttribute('aria-expanded', open ? 'true' : 'false');
    toggle.textContent = open ? 'Back to sign in' : 'Reset password';
  }
  if (cancel) cancel.hidden = !open;
  if (open) {
    showLoginError('');
    setError('reset-error', '');
    const input = $('recovery-password');
    if (input) {
      input.value = '';
      input.focus();
    }
    const fresh = $('reset-new-password');
    if (fresh) fresh.value = '';
  } else {
    const input = $('password');
    if (input) input.focus();
  }
}

async function resetPassword(event) {
  event.preventDefault();
  setError('reset-error', '');

  const recoveryInput = $('recovery-password');
  const newInput = $('reset-new-password');
  const recoveryPassword = recoveryInput ? recoveryInput.value : '';
  const newPassword = newInput ? newInput.value.trim() : '';

  if (!recoveryPassword) {
    setError('reset-error', 'Enter the server recovery password (TM_ADMIN_PASSWORD).');
    if (recoveryInput) recoveryInput.focus();
    return;
  }
  if (newPassword && newPassword.length < 4) {
    setError('reset-error', 'A new password needs at least 4 characters — or leave it blank to restore the default.');
    if (newInput) newInput.focus();
    return;
  }

  const button = $('reset-submit');
  setBusy(button, true);

  try {
    const result = await api('/api/admin/password/reset', {
      method: 'POST',
      body: { recoveryPassword, newPassword }
    });

    if (!result.ok) {
      const message = result.status === 401
        ? 'That recovery password did not match the server’s TM_ADMIN_PASSWORD.'
        : (result.data && result.data.error ? result.data.error : `Reset failed (${result.status}).`);
      setError('reset-error', message);
      return;
    }

    if (recoveryInput) recoveryInput.value = '';
    if (newInput) newInput.value = '';
    setResetOpen(false);
    A.hasPasswordOverride = Boolean(newPassword);
    await enterConsole();
    updatePasswordStatus();
    toast(result.data && result.data.resetToDefault
      ? 'Password reset to the environment default. Signed in.'
      : 'Password changed and signed in.', 'success');
    const heading = document.querySelector('#console-view h1');
    if (heading) {
      heading.setAttribute('tabindex', '-1');
      heading.focus();
    }
  } catch (error) {
    setError('reset-error', error.message);
  } finally {
    setBusy(button, false);
  }
}

/* ---------- security + analytics ---------- */

function updatePasswordStatus() {
  const node = $('password-status');
  if (!node) return;
  node.textContent = A.hasPasswordOverride
    ? 'A custom admin password is set. The environment password can still recover access.'
    : 'Using the TM_ADMIN_PASSWORD environment default.';
}

async function changePassword(event) {
  event.preventDefault();
  setError('password-error', '');

  const currentInput = $('current-password');
  const newInput = $('new-password');
  const confirmInput = $('confirm-password');
  const currentPassword = currentInput ? currentInput.value : '';
  const newPassword = newInput ? newInput.value.trim() : '';
  const confirmPassword = confirmInput ? confirmInput.value.trim() : '';

  if (!currentPassword) {
    setError('password-error', 'Enter the current admin password.');
    if (currentInput) currentInput.focus();
    return;
  }
  if (newPassword.length < 4 || newPassword.length > 200) {
    setError('password-error', 'The new password must be between 4 and 200 characters.');
    if (newInput) newInput.focus();
    return;
  }
  if (newPassword !== confirmPassword) {
    setError('password-error', 'The new password and confirmation do not match.');
    if (confirmInput) confirmInput.focus();
    return;
  }

  const button = $('password-submit');
  setBusy(button, true);
  try {
    const result = await api('/api/admin/password', {
      method: 'POST',
      body: { currentPassword, newPassword }
    });

    if (!result.ok) {
      const message = result.status === 401
        ? 'That current password is not right.'
        : (result.data && result.data.error ? result.data.error : `Password change failed (${result.status}).`);
      setError('password-error', message);
      return;
    }

    if (currentInput) currentInput.value = '';
    if (newInput) newInput.value = '';
    if (confirmInput) confirmInput.value = '';
    A.hasPasswordOverride = true;
    updatePasswordStatus();
    toast('Admin password changed.', 'success');
  } catch (error) {
    setError('password-error', error.message);
  } finally {
    setBusy(button, false);
  }
}

async function resetPasswordToDefault() {
  const confirmed = await confirmAction({
    title: 'Reset to the environment password?',
    message: 'The stored override is removed, so the server’s TM_ADMIN_PASSWORD becomes the active admin password again. This cannot be undone, but you can set a new password afterwards.',
    confirmLabel: 'Reset to default'
  });
  if (!confirmed) return;

  const button = $('password-reset-default');
  setBusy(button, true);
  try {
    await adminRequest('/api/admin/password/reset', {
      method: 'POST',
      body: { newPassword: '' }
    });
    A.hasPasswordOverride = false;
    updatePasswordStatus();
    toast('Admin password reset to the environment default.', 'success');
  } catch (error) {
    toast(error.message, 'error');
  } finally {
    setBusy(button, false);
  }
}

function fillUmami(settings) {
  const enabled = $('umami-enabled');
  const url = $('umami-url');
  const website = $('umami-website');
  const admin = $('umami-admin');
  if (enabled) enabled.checked = Boolean(settings.enabled);
  if (url) url.value = settings.trackerUrl || '';
  if (website) website.value = settings.websiteId || '';
  if (admin) admin.checked = Boolean(settings.enableAdminTracking);

  const status = $('umami-status');
  if (status) {
    status.textContent = settings.enabled
      ? `Tracking is on${settings.enableAdminTracking ? ', including this console' : ' for the public board'}.`
      : 'Tracking is off. Nothing is sent to Umami.';
  }
}

async function loadUmamiSettings() {
  setError('umami-error', '');
  try {
    const settings = await adminRequest('/api/admin/umami');
    fillUmami(settings || {});
  } catch (error) {
    setError('umami-error', `Could not load analytics settings. ${error.message}`);
  }
}

async function saveUmami(event) {
  event.preventDefault();
  setError('umami-error', '');

  const enabled = $('umami-enabled');
  const url = $('umami-url');
  const website = $('umami-website');
  const admin = $('umami-admin');

  const body = {
    enabled: Boolean(enabled && enabled.checked),
    trackerUrl: url ? url.value.trim() : '',
    websiteId: website ? website.value.trim() : '',
    enableAdminTracking: Boolean(admin && admin.checked)
  };

  if (body.enabled && !body.trackerUrl) {
    setError('umami-error', 'A tracker URL is required when tracking is enabled.');
    if (url) url.focus();
    return;
  }

  const button = $('umami-submit');
  setBusy(button, true);
  try {
    const saved = await adminRequest('/api/admin/umami', { method: 'PUT', body });
    fillUmami(saved || body);
    toast('Analytics settings saved.', 'success');
  } catch (error) {
    setError('umami-error', error.message);
    toast(error.message, 'error');
  } finally {
    setBusy(button, false);
  }
}

/* ---------- admin tools: backups, ranking, export/import, undo ---------- */

async function endpointAvailable(path) {
  try {
    const response = await fetch(path, {
      method: 'HEAD',
      credentials: 'same-origin',
      cache: 'no-store',
      headers: { Accept: 'application/json' }
    });
    return response.ok;
  } catch (error) {
    return false;
  }
}

function loadAdminTools() {
  A.undoAvailable = true;
  loadBackups();
  loadRanking();
  loadDataTools();
  loadAudit();
}

/* ----- audit log ----- */

function auditFilterQuery() {
  const params = new URLSearchParams();
  const fields = [
    ['audit-actor', 'actor'],
    ['audit-action', 'action'],
    ['audit-entity-type', 'entity_type'],
    ['audit-ip', 'ip'],
    ['audit-status', 'status'],
    ['audit-from', 'from'],
    ['audit-to', 'to']
  ];
  fields.forEach(([id, key]) => {
    const node = $(id);
    const value = node && node.value != null ? String(node.value).trim() : '';
    if (value) params.set(key, value);
  });
  params.set('limit', String(A.auditLimit));
  params.set('offset', String(A.auditOffset));
  return params.toString();
}

function formatAuditTime(value) {
  if (!value) return '';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return String(value);
  return date.toLocaleString('en-GB', { dateStyle: 'short', timeStyle: 'medium' });
}

function renderAudit() {
  const tbody = $('audit-tbody');
  if (!tbody) return;
  const entries = A.auditEntries || [];

  const empty = $('audit-empty');
  if (empty) empty.hidden = entries.length > 0;

  tbody.innerHTML = entries.map((entry) => {
    const status = String(entry.status || entry.outcome || '');
    const statusClass = status === 'success' || status === 'failure' || status === 'denied'
      ? `audit-status--${status}`
      : '';
    const actor = entry.actorUsername || entry.actorId || entry.actorType || '';
    const actorMeta = [entry.actorType, entry.actorRole].filter(Boolean).join(' · ');
    const entity = entry.entityType
      ? `${entry.entityType}${entry.entityId ? ` #${entry.entityId}` : ''}`
      : '';
    const meta = entry.metadata && typeof entry.metadata === 'object'
      ? JSON.stringify(entry.metadata, null, 2)
      : '';
    const details = meta && meta !== '{}'
      ? `<details class="audit-details"><summary>View</summary><pre>${esc(meta)}</pre></details>`
      : '';

    return `
      <tr>
        <td class="audit-time" title="${esc(entry.createdAt || '')}">${esc(formatAuditTime(entry.createdAt))}</td>
        <td>${esc(actor)}${actorMeta ? `<br><span class="hint">${esc(actorMeta)}</span>` : ''}</td>
        <td class="audit-ip">${esc(entry.ip || '')}</td>
        <td><code>${esc(entry.action || '')}</code></td>
        <td>${esc(entity)}</td>
        <td>${esc(entry.summary || '')}</td>
        <td><span class="audit-status ${statusClass}">${esc(status || 'unknown')}</span></td>
        <td>${details}</td>
      </tr>
    `;
  }).join('');

  const from = entries.length ? A.auditOffset + 1 : 0;
  const to = A.auditOffset + entries.length;
  const count = $('audit-count');
  if (count) {
    count.textContent = A.auditTotal
      ? `Showing ${from}–${to} of ${A.auditTotal} audit ${A.auditTotal === 1 ? 'entry' : 'entries'}.`
      : 'No audit entries match these filters.';
  }
  const page = $('audit-page');
  if (page) {
    page.textContent = A.auditTotal
      ? `${from}–${to} of ${A.auditTotal}`
      : '0 entries';
  }
  const prev = $('audit-prev');
  const next = $('audit-next');
  if (prev) prev.disabled = A.auditOffset <= 0;
  if (next) next.disabled = A.auditOffset + entries.length >= A.auditTotal;
}

async function loadAudit() {
  const panel = $('audit-panel');
  if (!panel) return;

  let result;
  try {
    result = await api('/api/admin/audit?' + auditFilterQuery());
  } catch (error) {
    setError('audit-error', error.message);
    return;
  }

  if (!result.ok) {
    if (result.status === 401) {
      handleSessionLost();
      return;
    }
    if (isUnavailable(result.status)) {
      panel.hidden = true;
      return;
    }
    setError('audit-error', errorMessage(result));
    return;
  }

  setError('audit-error', '');
  panel.hidden = false;
  const data = result.data || {};
  A.auditEntries = Array.isArray(data.entries) ? data.entries : [];
  A.auditTotal = num(data.total);
  A.auditOffset = num(data.offset);
  A.auditLimit = num(data.limit) || A.auditLimit;
  renderAudit();
}

/* ----- backups ----- */

function normalizeBackups(payload) {
  const raw = payload && Array.isArray(payload.backups) ? payload.backups : [];
  return raw
    .filter((entry) => entry && entry.name)
    .map((entry) => ({
      name: String(entry.name),
      sizeBytes: num(entry.sizeBytes),
      createdAt: entry.createdAt == null ? null : String(entry.createdAt)
    }));
}

function renderBackups(backups) {
  const list = $('backup-list');
  if (!list) return;

  if (!backups.length) {
    list.innerHTML = '<li class="empty-inline">No snapshots yet. The first one is a click away.</li>';
    return;
  }

  list.innerHTML = backups.map((backup) => {
    const href = `/api/admin/backups/${encodeURIComponent(backup.name)}`;
    const relative = relativeTime(backup.createdAt);
    const date = backup.createdAt ? new Date(backup.createdAt) : null;
    const exact = date && !Number.isNaN(date.getTime())
      ? date.toLocaleString('en-GB', { dateStyle: 'medium', timeStyle: 'short' })
      : '';
    return `
      <li class="backup-row">
        <div class="backup-row__main">
          <a class="backup-row__name" href="${esc(href)}" download>${esc(backup.name)}</a>
          <span class="backup-row__meta"${exact ? ` title="${esc(exact)}"` : ''}>
            ${esc(formatBytes(backup.sizeBytes))}${relative ? ` · ${esc(relative)}` : ''}
          </span>
        </div>
        <a class="btn btn--ghost btn--sm" href="${esc(href)}" download
           aria-label="Download ${esc(backup.name)}">Download</a>
      </li>
    `;
  }).join('');
}

async function loadBackups() {
  const panel = $('backups-panel');
  if (!panel) return;

  let result;
  try {
    result = await api('/api/admin/backups');
  } catch (error) {
    panel.hidden = true;
    return;
  }

  if (!result.ok) {
    if (result.status === 401) {
      handleSessionLost();
      return;
    }
    /* No backups endpoint (or a transient problem): keep the panel out of the way. */
    panel.hidden = true;
    return;
  }

  panel.hidden = false;
  renderBackups(normalizeBackups(result.data));
}

async function createBackup() {
  const button = $('backup-now');
  const panel = $('backups-panel');
  setError('backups-error', '');
  setBusy(button, true);

  try {
    const result = await api('/api/admin/backups', { method: 'POST' });
    if (!result.ok) {
      if (isUnavailable(result.status)) {
        if (panel) panel.hidden = true;
        return;
      }
      if (result.status === 401) {
        handleSessionLost();
        return;
      }
      setError('backups-error', errorMessage(result));
      return;
    }

    const created = result.data && result.data.backup ? result.data.backup : null;
    toast(created && created.name
      ? `Backup saved as ${created.name}.`
      : 'Backup created.', 'success');
    await loadBackups();
  } catch (error) {
    setError('backups-error', error.message);
  } finally {
    setBusy(button, false);
  }
}

/* ----- ranking tie-break ----- */

function setRankingStatus(value) {
  const status = $('tiebreak-status');
  if (!status) return;
  status.textContent = value === 'name'
    ? 'Level scores are ordered alphabetically by name.'
    : 'Level scores fall back to episode wins, then the alphabet.';
}

async function loadRanking() {
  const panel = $('ranking-panel');
  if (!panel) return;

  let result;
  try {
    result = await api('/api/admin/ranking');
  } catch (error) {
    panel.hidden = true;
    return;
  }

  if (!result.ok) {
    if (result.status === 401) {
      handleSessionLost();
      return;
    }
    panel.hidden = true;
    return;
  }

  panel.hidden = false;
  const select = $('tiebreak-select');
  const value = result.data && result.data.tieBreak === 'name' ? 'name' : 'wins';
  if (select) select.value = value;
  setRankingStatus(value);
}

async function saveRanking() {
  const select = $('tiebreak-select');
  const panel = $('ranking-panel');
  if (!select) return;

  const value = select.value === 'name' ? 'name' : 'wins';
  setError('ranking-error', '');
  select.disabled = true;

  try {
    const result = await api('/api/admin/ranking', {
      method: 'PUT',
      body: { tieBreak: value }
    });

    if (!result.ok) {
      if (isUnavailable(result.status)) {
        if (panel) panel.hidden = true;
        return;
      }
      if (result.status === 401) {
        handleSessionLost();
        return;
      }
      setError('ranking-error', errorMessage(result));
      return;
    }

    const saved = result.data && result.data.tieBreak === 'name' ? 'name' : 'wins';
    select.value = saved;
    setRankingStatus(saved);
    toast('Tie-break updated.', 'success');
  } catch (error) {
    setError('ranking-error', error.message);
  } finally {
    select.disabled = false;
  }
}

/* ----- export / import ----- */

async function loadDataTools() {
  const panel = $('data-panel');
  if (!panel) return;

  const available = await endpointAvailable('/api/admin/export');
  panel.hidden = !available;
}

async function exportJson() {
  const button = $('export-json');
  const panel = $('data-panel');
  const status = $('export-status');
  setBusy(button, true);

  try {
    const response = await fetch('/api/admin/export', {
      credentials: 'same-origin',
      cache: 'no-store',
      headers: { Accept: 'application/json' }
    });

    if (response.status === 401) {
      handleSessionLost();
      return;
    }
    if (isUnavailable(response.status)) {
      if (panel) panel.hidden = true;
      return;
    }
    if (!response.ok) {
      if (status) status.textContent = `Export failed (${response.status}).`;
      return;
    }

    const blob = await response.blob();
    const stamp = new Date().toISOString().slice(0, 19).replace(/[:T]/g, '-');
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = `taskmaster-export-${stamp}.json`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 2000);

    if (status) status.textContent = `Exported just now (${formatBytes(blob.size)}).`;
    toast('Export downloaded.', 'success');
  } catch (error) {
    if (status) status.textContent = 'Could not export — check your connection.';
  } finally {
    setBusy(button, false);
  }
}

function validateExport(data) {
  if (!data || typeof data !== 'object' || Array.isArray(data)) {
    return { ok: false, error: 'That file is not a Taskmaster export.' };
  }
  if (data.app && data.app !== 'taskmaster') {
    return { ok: false, error: 'That export belongs to a different app.' };
  }
  for (const key of ['people', 'teams', 'episodes', 'scores']) {
    if (!Array.isArray(data[key])) {
      return { ok: false, error: `That file is missing its “${key}” list.` };
    }
  }
  return { ok: true, data };
}

function importCounts(data) {
  const nested = data.episodes.reduce((total, episode) =>
    total + (episode && Array.isArray(episode.tasks) ? episode.tasks.length : 0), 0);
  const tasks = Array.isArray(data.tasks) ? data.tasks.length : nested;
  return {
    people: data.people.length,
    teams: data.teams.length,
    episodes: data.episodes.length,
    tasks,
    scores: data.scores.length
  };
}

function renderImportSummary(data, fileName) {
  const summary = $('import-summary');
  if (!summary) return;

  const counts = importCounts(data);
  let exported = '';
  if (data.exportedAt) {
    const date = new Date(data.exportedAt);
    if (!Number.isNaN(date.getTime())) {
      exported = date.toLocaleString('en-GB', { dateStyle: 'medium', timeStyle: 'short' });
    }
  }

  summary.innerHTML = `
    <p class="import-summary__title">${esc(fileName || 'Selected file')}</p>
    <ul class="import-counts">
      <li><b>${counts.people}</b> people</li>
      <li><b>${counts.teams}</b> teams</li>
      <li><b>${counts.episodes}</b> episodes</li>
      <li><b>${counts.tasks}</b> tasks</li>
      <li><b>${counts.scores}</b> scores</li>
    </ul>
    <p class="hint">${exported ? `Exported ${esc(exported)}` : 'No export date recorded'}${data.version ? ` · v${esc(String(data.version))}` : ''}</p>
  `;
  summary.hidden = false;
}

function syncImportSubmit() {
  const box = $('import-confirm');
  const button = $('import-submit');
  if (button) button.disabled = !(A.importData && box && box.checked);
}

function clearImportPreview() {
  A.importData = null;
  const summary = $('import-summary');
  const wrap = $('import-confirm-wrap');
  const box = $('import-confirm');
  if (summary) {
    summary.hidden = true;
    summary.innerHTML = '';
  }
  if (wrap) wrap.hidden = true;
  if (box) box.checked = false;
  syncImportSubmit();
}

function resetImportUi() {
  clearImportPreview();
  const input = $('import-file');
  if (input) input.value = '';
}

function onImportFile(event) {
  const input = event.target;
  const file = input.files && input.files[0];
  setError('import-error', '');
  clearImportPreview();

  if (!file) return;

  if (file.size > 16 * 1024 * 1024) {
    setError('import-error', 'That file is larger than 16 MB. Check that it is the right export.');
    input.value = '';
    return;
  }

  const reader = new FileReader();
  reader.onload = () => {
    let parsed = null;
    try {
      parsed = JSON.parse(String(reader.result || ''));
    } catch (error) {
      setError('import-error', 'That file is not valid JSON.');
      input.value = '';
      return;
    }

    const candidate = parsed && parsed.data ? parsed.data : parsed;
    const shape = validateExport(candidate);
    if (!shape.ok) {
      setError('import-error', shape.error);
      input.value = '';
      return;
    }

    A.importData = shape.data;
    renderImportSummary(shape.data, file.name);
    const wrap = $('import-confirm-wrap');
    if (wrap) wrap.hidden = false;
    syncImportSubmit();
  };
  reader.onerror = () => setError('import-error', 'That file could not be read.');
  reader.readAsText(file);
}

function hideImportBlock() {
  const block = $('import-block');
  if (!block) return;
  block.innerHTML = '<h3>Import</h3><p class="hint">Import is not available on this server.</p>';
}

async function runImport() {
  const box = $('import-confirm');
  if (!A.importData) {
    setError('import-error', 'Choose an export file first.');
    return;
  }
  if (!box || !box.checked) {
    setError('import-error', 'Tick the confirmation before replacing the board.');
    return;
  }

  const counts = importCounts(A.importData);
  const confirmed = await confirmAction({
    title: 'Replace the whole board?',
    message: `This deletes the current board and loads ${counts.people} people, ${counts.teams} teams, ` +
      `${counts.episodes} episodes and ${counts.scores} scores from the file. Export first if you might want it back.`,
    confirmLabel: 'Replace board'
  });
  if (!confirmed) return;

  const data = A.importData;
  const button = $('import-submit');
  setBusy(button, true);
  setError('import-error', '');

  try {
    const result = await api('/api/admin/import', {
      method: 'POST',
      body: { confirm: true, mode: 'replace', data }
    });

    if (!result.ok) {
      if (isUnavailable(result.status)) {
        hideImportBlock();
        return;
      }
      if (result.status === 401) {
        handleSessionLost();
        return;
      }
      setError('import-error', errorMessage(result));
      return;
    }

    resetImportUi();
    toast('Board replaced from the export.', 'success');
    await refreshAfterMutation('Import');
  } catch (error) {
    setError('import-error', error.message);
  } finally {
    setBusy(button, false);
    syncImportSubmit();
  }
}

/* ----- undo ----- */

function showUndoAffordance(message) {
  A.canUndo = true;
  const button = $('undo-btn');
  if (button && A.undoAvailable) button.hidden = false;
  toast(message, 'success', A.undoAvailable
    ? { label: 'Undo', onClick: () => runUndo() }
    : null);
}

function markUndoUnavailable() {
  A.undoAvailable = false;
  A.canUndo = false;
  const button = $('undo-btn');
  if (button) button.hidden = true;
  toast('Undo is not available on this server.', 'info');
}

const UNDO_LABELS = {
  task_scores: 'the last task scores',
  episode_scores: 'the last episode scores',
  scores_create: 'the last scores',
  score_delete: 'the last score removal',
  import: 'the last import'
};

async function runUndo() {
  const button = $('undo-btn');
  if (button) setBusy(button, true);

  try {
    const result = await api('/api/admin/undo', { method: 'POST' });

    if (isUnavailable(result.status)) {
      markUndoUnavailable();
      return;
    }
    if (result.status === 401) {
      handleSessionLost();
      return;
    }
    if (result.status === 409) {
      A.canUndo = false;
      if (button) button.hidden = true;
      toast('Nothing to undo.', 'info');
      return;
    }
    if (!result.ok) {
      toast(errorMessage(result), 'error');
      return;
    }

    A.canUndo = false;
    if (button) button.hidden = true;

    const undone = result.data && result.data.undone;
    const kind = undone && UNDO_LABELS[undone.kind] ? UNDO_LABELS[undone.kind] : 'the last change';
    toast(`Undid ${kind}.`, 'success');
    await refreshAfterMutation('Undo');
  } catch (error) {
    toast(error.message, 'error');
  } finally {
    if (button) setBusy(button, false);
  }
}

/* ---------- static event binding ---------- */

function bindEvents() {
  const loginForm = $('login-form');
  if (loginForm) {
    loginForm.addEventListener('submit', login);
    const password = $('password');
    if (password) password.addEventListener('input', () => showLoginError(''));
  }

  if ($('reset-toggle')) {
    $('reset-toggle').addEventListener('click', () => {
      const form = $('reset-form');
      setResetOpen(form ? form.hidden : false);
    });
  }
  if ($('reset-cancel')) {
    $('reset-cancel').addEventListener('click', () => setResetOpen(false));
  }
  if ($('reset-form')) {
    $('reset-form').addEventListener('submit', resetPassword);
    $('reset-form').addEventListener('input', () => setError('reset-error', ''));
  }

  if ($('logout-btn')) $('logout-btn').addEventListener('click', logout);
  if ($('refresh-btn')) {
    $('refresh-btn').addEventListener('click', async () => {
      const button = $('refresh-btn');
      setBusy(button, true);
      try {
        await refreshState();
        showBanner('');
        toast('Data refreshed.', 'success');
      } catch (error) {
        showBanner(error.message);
        toast(error.message, 'error');
      } finally {
        setBusy(button, false);
        updateControls();
      }
    });
  }

  const scoreForm = $('score-form');
  if (scoreForm) {
    scoreForm.addEventListener('submit', (event) => {
      event.preventDefault();
      addDraftRow();
    });
    scoreForm.addEventListener('input', () => setError('upload-error', ''));
  }

  if ($('upload-episode')) $('upload-episode').addEventListener('change', onUploadEpisodeChange);

  if ($('score-task')) {
    $('score-task').addEventListener('change', () => {
      const select = $('score-task');
      A.selectedTaskId = select && select.value ? Number(select.value) : null;
    });
  }

  document.querySelectorAll('input[name="subject-type"]').forEach((input) => {
    input.addEventListener('change', () => {
      if (!input.checked) return;
      A.subjectType = input.value === 'team' ? 'team' : 'person';
      renderSubjectControls();
      updateControls();
    });
  });

  if ($('score-subject')) {
    $('score-subject').addEventListener('change', () => {
      const select = $('score-subject');
      A.selectedSubject[A.subjectType] = select && select.value ? Number(select.value) : null;
    });
  }

  if ($('draft-list')) {
    $('draft-list').addEventListener('click', (event) => {
      const button = event.target.closest('[data-draft-remove]');
      if (!button) return;
      const key = Number(button.dataset.draftRemove);
      A.draft = A.draft.filter((row) => row.key !== key);
      renderDraft();
      updateControls();
    });
  }

  if ($('save-scores')) $('save-scores').addEventListener('click', saveEpisodeScores);
  if ($('discard-draft')) $('discard-draft').addEventListener('click', discardDraft);

  const csvForm = $('csv-form');
  if (csvForm) {
    csvForm.addEventListener('submit', (event) => {
      event.preventDefault();
      importCsv();
    });
    csvForm.addEventListener('input', () => setError('csv-error', ''));
  }
  if ($('csv-example')) $('csv-example').addEventListener('click', insertCsvExample);
  if ($('csv-file')) {
    $('csv-file').addEventListener('change', (event) => {
      const input = event.target;
      const file = input.files && input.files[0];
      loadCsvFile(file);
      input.value = '';
    });
  }
  bindCsvDropZone($('csv-drop'));
  bindCsvDropZone($('csv-input'));

  const episodeForm = $('episode-form');
  if (episodeForm) {
    episodeForm.addEventListener('submit', createEpisode);
    episodeForm.addEventListener('input', () => setError('episodes-error', ''));
  }

  const personForm = $('person-form');
  if (personForm) {
    personForm.addEventListener('submit', createPerson);
    personForm.addEventListener('input', () => setError('people-error', ''));
  }

  const teamForm = $('team-form');
  if (teamForm) {
    teamForm.addEventListener('submit', createTeam);
    teamForm.addEventListener('input', () => setError('teams-error', ''));
  }

  const teamMembers = $('team-members');
  if (teamMembers) {
    teamMembers.addEventListener('change', () => {
      A.teamChecked.clear();
      teamMembers.querySelectorAll('input[name="team-member"]:checked').forEach((box) => {
        A.teamChecked.add(Number(box.value));
      });
    });
  }

  const episodeList = $('episode-list');
  if (episodeList) {
    episodeList.addEventListener('click', (event) => {
      const button = event.target.closest('[data-action]');
      if (!button) return;
      const id = Number(button.dataset.id);
      const action = button.dataset.action;
      if (action === 'delete-episode') deleteEpisode(id, button);
      else if (action === 'edit-episode') beginEpisodeEdit(id);
      else if (action === 'cancel-episode-edit') cancelEpisodeEdit();
      else if (action === 'delete-task') deleteTask(id, button);
    });
    episodeList.addEventListener('submit', (event) => {
      const taskForm = event.target.closest('form.task-add');
      if (taskForm) {
        event.preventDefault();
        addTask(taskForm);
        return;
      }
      const editForm = event.target.closest('form[data-edit-episode]');
      if (editForm) {
        event.preventDefault();
        saveEpisodeEdit(editForm, Number(editForm.dataset.editEpisode));
      }
    });
    episodeList.addEventListener('input', (event) => {
      const form = event.target.closest('form.task-add');
      if (!form) return;
      A.taskDrafts.set(Number(form.dataset.episodeId), event.target.value);
    });
  }

  const peopleList = $('people-list');
  if (peopleList) {
    peopleList.addEventListener('click', (event) => {
      const button = event.target.closest('[data-action]');
      if (!button) return;
      const id = Number(button.dataset.id);
      const action = button.dataset.action;

      if (action === 'delete-person') {
        deletePerson(id, button);
      } else if (action === 'edit-person') {
        beginPersonEdit(id);
      } else if (action === 'cancel-person-edit') {
        cancelEdits();
      } else if (action === 'upload-person-photo') {
        const input = peopleList.querySelector(`input[data-photo-kind="person"][data-id="${id}"]`);
        if (input) input.click();
      } else if (action === 'remove-person-photo') {
        const person = personById(id);
        removePhoto('person', id, person ? person.name : '');
      }
    });

    peopleList.addEventListener('change', (event) => {
      const input = event.target.closest('input[data-photo-kind="person"]');
      if (!input) return;
      const file = input.files && input.files[0];
      const id = Number(input.dataset.id);
      uploadPhoto('person', id, file);
      input.value = '';
    });

    peopleList.addEventListener('submit', (event) => {
      const form = event.target.closest('form[data-edit-person]');
      if (!form) return;
      event.preventDefault();
      savePersonEdit(form, Number(form.dataset.editPerson));
    });
  }

  const teamsList = $('teams-list');
  if (teamsList) {
    teamsList.addEventListener('click', (event) => {
      const button = event.target.closest('[data-action]');
      if (!button) return;
      const id = Number(button.dataset.id);
      const action = button.dataset.action;

      if (action === 'delete-team') {
        deleteTeam(id, button);
      } else if (action === 'edit-team') {
        beginTeamEdit(id);
      } else if (action === 'cancel-team-edit') {
        cancelEdits();
      } else if (action === 'upload-team-photo') {
        const input = teamsList.querySelector(`input[data-photo-kind="team"][data-id="${id}"]`);
        if (input) input.click();
      } else if (action === 'remove-team-photo') {
        const team = teamById(id);
        removePhoto('team', id, team ? team.name : '');
      }
    });

    teamsList.addEventListener('change', (event) => {
      const photoInput = event.target.closest('input[data-photo-kind="team"]');
      if (photoInput) {
        const file = photoInput.files && photoInput.files[0];
        uploadPhoto('team', Number(photoInput.dataset.id), file);
        photoInput.value = '';
        return;
      }

      const box = event.target.closest('input[name="edit-team-member"]');
      if (box) {
        const id = Number(box.value);
        if (box.checked) A.editTeamMembers.add(id);
        else A.editTeamMembers.delete(id);
      }
    });

    teamsList.addEventListener('submit', (event) => {
      const form = event.target.closest('form[data-edit-team]');
      if (!form) return;
      event.preventDefault();
      saveTeamEdit(form, Number(form.dataset.editTeam));
    });
  }

  if ($('ledger-episode')) {
    $('ledger-episode').addEventListener('change', () => {
      const select = $('ledger-episode');
      A.ledgerEpisodeId = select && select.value ? Number(select.value) : null;
      renderLedger();
    });
  }

  if ($('ledger-list')) {
    $('ledger-list').addEventListener('click', (event) => {
      const button = event.target.closest('[data-action="delete-score"]');
      if (button) deleteScore(Number(button.dataset.id), button);
    });
  }

  const passwordForm = $('password-form');
  if (passwordForm) {
    passwordForm.addEventListener('submit', changePassword);
    passwordForm.addEventListener('input', () => setError('password-error', ''));
  }
  if ($('password-reset-default')) {
    $('password-reset-default').addEventListener('click', resetPasswordToDefault);
  }

  const umamiForm = $('umami-form');
  if (umamiForm) {
    umamiForm.addEventListener('submit', saveUmami);
    umamiForm.addEventListener('input', () => setError('umami-error', ''));
  }

  if ($('backup-now')) $('backup-now').addEventListener('click', createBackup);
  if ($('tiebreak-select')) $('tiebreak-select').addEventListener('change', saveRanking);
  if ($('export-json')) $('export-json').addEventListener('click', exportJson);
  if ($('import-file')) $('import-file').addEventListener('change', onImportFile);
  if ($('import-confirm')) $('import-confirm').addEventListener('change', syncImportSubmit);
  if ($('import-submit')) $('import-submit').addEventListener('click', runImport);
  if ($('undo-btn')) $('undo-btn').addEventListener('click', () => runUndo());

  const auditFilters = $('audit-filters');
  if (auditFilters) {
    auditFilters.addEventListener('submit', (event) => {
      event.preventDefault();
      A.auditOffset = 0;
      loadAudit();
    });
    auditFilters.addEventListener('input', () => setError('audit-error', ''));
  }
  if ($('audit-clear')) {
    $('audit-clear').addEventListener('click', () => {
      ['audit-actor', 'audit-action', 'audit-entity-type', 'audit-ip', 'audit-status', 'audit-from', 'audit-to']
        .forEach((id) => { const node = $(id); if (node) node.value = ''; });
      A.auditOffset = 0;
      loadAudit();
    });
  }
  if ($('audit-prev')) {
    $('audit-prev').addEventListener('click', () => {
      A.auditOffset = Math.max(0, A.auditOffset - A.auditLimit);
      loadAudit();
    });
  }
  if ($('audit-next')) {
    $('audit-next').addEventListener('click', () => {
      A.auditOffset += A.auditLimit;
      loadAudit();
    });
  }

  window.addEventListener('beforeunload', (event) => {
    if (A.leaving) return;
    const csv = $('csv-input');
    if (A.draft.length || (csv && csv.value.trim())) {
      event.preventDefault();
      event.returnValue = '';
    }
  });

  /* In-app guard for links, so a staged draft is never lost by a stray click. */
  document.addEventListener('click', async (event) => {
    if (!A.draft.length || event.defaultPrevented) return;

    const link = event.target.closest('a[href]');
    if (!link || link.hasAttribute('download')) return;

    let url;
    try {
      url = new URL(link.href, window.location.href);
    } catch (error) {
      return;
    }
    if (!/^https?:$/.test(url.protocol)) return;
    if (url.origin === window.location.origin &&
        url.pathname === window.location.pathname &&
        url.search === window.location.search) {
      return;
    }

    event.preventDefault();
    const count = A.draft.length;
    const confirmed = await confirmAction({
      title: 'Leave with staged rows?',
      message: `${count} unsaved ${count === 1 ? 'row' : 'rows'} will be discarded. Nothing has been written to the server.`,
      confirmLabel: 'Leave'
    });
    if (confirmed) {
      A.leaving = true;
      window.location.assign(link.href);
    }
  });
}

/* ---------- footer version ---------- */

async function loadVersion() {
  const node = document.querySelector('[data-version]');
  if (!node) return;

  try {
    const result = await api('/api/version');
    if (!result.ok) return;

    const payload = result.data;
    const raw = payload && typeof payload.version === 'string' ? payload.version.trim() : '';
    const version = raw ? raw.replace(/^v/i, '').trim() : '';
    if (!version) return;
    node.textContent = `v${version.slice(0, 32)}`;
  } catch (error) {
    /* The version label is decoration; leave it out if the endpoint is missing. */
  }
}

/* ---------- boot ---------- */

async function init() {
  bindEvents();
  loadVersion();

  try {
    const session = await api('/api/admin/session');
    if (session.ok && session.data && session.data.authenticated) {
      A.hasPasswordOverride = Boolean(session.data.hasPasswordOverride);
      await enterConsole();
    } else {
      showLogin(session.ok ? '' : 'Could not check your session. Try signing in.');
    }
  } catch (error) {
    showLogin('Could not reach the server. Try signing in.');
  }
}

init();
