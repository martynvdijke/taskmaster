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
  taskDrafts: new Map()
};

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

function normalizeState(raw) {
  const source = raw && typeof raw === 'object' ? raw : {};

  const people = Array.isArray(source.people)
    ? source.people.filter(Boolean).map((person) => ({
        id: num(person.id),
        name: String(person.name == null ? '' : person.name)
      }))
    : [];

  const teams = Array.isArray(source.teams)
    ? source.teams.filter(Boolean).map((team) => ({
        id: num(team.id),
        name: String(team.name == null ? '' : team.name),
        memberIds: Array.isArray(team.memberIds) ? team.memberIds.map(num) : []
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

  if (options.body !== undefined) {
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

function toast(message, type = 'success') {
  const host = $('toasts');
  if (!host) return;
  const node = document.createElement('div');
  node.className = `toast toast--${type === 'error' ? 'error' : 'success'}`;
  node.setAttribute('role', type === 'error' ? 'alert' : 'status');
  node.textContent = message;
  host.appendChild(node);
  window.setTimeout(() => node.remove(), type === 'error' ? 7000 : 4500);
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

const FORM_ERROR_IDS = ['upload-error', 'csv-error', 'episodes-error', 'people-error', 'teams-error', 'ledger-error'];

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
  hint.textContent = `${episodeLabel(episode)} · ${date} · ${episode.tasks.length} ${episode.tasks.length === 1 ? 'task' : 'tasks'} · ${existing} existing ${existing === 1 ? 'score' : 'scores'} will be replaced.`;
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
            <button type="button" class="row-remove" data-action="delete-episode" data-id="${episode.id}"
                    aria-label="Delete episode ${episode.number}${episode.name ? `: ${esc(episode.name)}` : ''}">
              <span aria-hidden="true">×</span>
            </button>
          </span>
        </div>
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

  list.innerHTML = A.state.people.map((person) => `
    <li class="admin-item">
      <div class="admin-item__head">
        <span class="badge badge--person">Person</span>
        <span class="admin-item__title">${esc(person.name || 'Unnamed contestant')}</span>
        <span class="admin-item__actions">
          <button type="button" class="row-remove" data-action="delete-person" data-id="${person.id}"
                  aria-label="Delete person ${esc(person.name || 'Unnamed contestant')}">
            <span aria-hidden="true">×</span>
          </button>
        </span>
      </div>
    </li>
  `).join('');
}

function renderTeams() {
  const list = $('teams-list');
  if (!list) return;

  if (!A.state || !A.state.teams.length) {
    list.innerHTML = '<li class="empty-inline">No teams yet. Team scores will count for every member.</li>';
    return;
  }

  list.innerHTML = A.state.teams.map((team) => {
    const members = team.memberIds
      .map((id) => personById(id))
      .filter(Boolean)
      .map((person) => person.name || 'Unnamed');
    return `
      <li class="admin-item">
        <div class="admin-item__head">
          <span class="badge badge--team">Team</span>
          <span class="admin-item__title">${esc(team.name || 'Unnamed team')}</span>
          <span class="admin-item__actions">
            <button type="button" class="row-remove" data-action="delete-team" data-id="${team.id}"
                    aria-label="Delete team ${esc(team.name || 'Unnamed team')}">
              <span aria-hidden="true">×</span>
            </button>
          </span>
        </div>
        <p class="hint" style="margin-top:4px">${esc(members.length ? members.join(' · ') : 'No members assigned')}</p>
      </li>
    `;
  }).join('');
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

  try {
    await refreshState();
  } catch (error) {
    showBanner(`Could not load the current data. ${error.message}`);
    toast('Could not load the current data.', 'error');
    updateControls();
  }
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

  A.draft.push({
    key: ++A.draftSeq,
    episodeId: episode.id,
    taskId,
    personId: A.subjectType === 'person' ? subject.id : null,
    teamId: A.subjectType === 'team' ? subject.id : null,
    points,
    subjectType: A.subjectType,
    subjectName: subject.name || 'Unnamed',
    taskTitle: task ? task.title : null
  });

  renderDraft();
  updateControls();
}

async function saveEpisodeScores() {
  if (!A.state || !A.draft.length || A.uploadEpisodeId == null) return;

  const episode = findEpisode(A.uploadEpisodeId);
  if (!episode) return;

  const existing = A.state.scores.filter((score) => score.episodeId === episode.id).length;
  const count = A.draft.length;
  const existingPart = existing
    ? `This deletes all ${existing} existing ${existing === 1 ? 'score' : 'scores'} for ${episodeLabel(episode)} and writes ${count} staged ${count === 1 ? 'score' : 'scores'}.`
    : `This writes ${count} staged ${count === 1 ? 'score' : 'scores'} to ${episodeLabel(episode)}. There are no existing scores to delete.`;
  const confirmed = await confirmAction({
    title: `Replace scores for Episode ${episode.number}?`,
    message: `${existingPart} It cannot be undone.`,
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
    toast(`Replaced Episode ${episode.number} with ${count} ${count === 1 ? 'score' : 'scores'}.`, 'success');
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
  const name = input ? input.value.trim() : '';
  if (!name) {
    setError('people-error', 'Give the contestant a name.');
    if (input) input.focus();
    return;
  }

  const button = $('person-submit');
  setBusy(button, true);

  try {
    await adminRequest('/api/admin/people', { method: 'POST', body: { name } });
    if (input) input.value = '';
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

/* ---------- static event binding ---------- */

function bindEvents() {
  const loginForm = $('login-form');
  if (loginForm) {
    loginForm.addEventListener('submit', login);
    const password = $('password');
    if (password) password.addEventListener('input', () => showLoginError(''));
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
      if (button.dataset.action === 'delete-episode') deleteEpisode(id, button);
      else if (button.dataset.action === 'delete-task') deleteTask(id, button);
    });
    episodeList.addEventListener('submit', (event) => {
      const form = event.target.closest('form.task-add');
      if (!form) return;
      event.preventDefault();
      addTask(form);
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
      const button = event.target.closest('[data-action="delete-person"]');
      if (button) deletePerson(Number(button.dataset.id), button);
    });
  }

  const teamsList = $('teams-list');
  if (teamsList) {
    teamsList.addEventListener('click', (event) => {
      const button = event.target.closest('[data-action="delete-team"]');
      if (button) deleteTeam(Number(button.dataset.id), button);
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

  window.addEventListener('beforeunload', (event) => {
    const csv = $('csv-input');
    if (A.draft.length || (csv && csv.value.trim())) {
      event.preventDefault();
      event.returnValue = '';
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
      await enterConsole();
    } else {
      showLogin(session.ok ? '' : 'Could not check your session. Try signing in.');
    }
  } catch (error) {
    showLogin('Could not reach the server. Try signing in.');
  }
}

init();
