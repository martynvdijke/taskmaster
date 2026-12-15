'use strict';

/* Taskmaster Points — public dashboard.
   Vanilla JS, no build step. Rankings and series are derived from scores here
   as well as on the server, so a half-filled API payload never breaks the board. */

/* Chart inks stay inside the wax / brass / bone family so the whole board
   reads as one stamp. Dashes take over once the tones run out. */
const PALETTE = [
  '#e0b04a', '#d7443e', '#f2e8d5', '#a8202f',
  '#b9895f', '#9a9a9a', '#e3c778', '#c0605a',
  '#7d6f5c', '#f5d98f', '#a33a42', '#d9d0be'
];
const DASHES = ['7 4', '2 4', '11 5'];

const PHOTO_VERSION = Date.now().toString(36);

const pageState = {
  mode: 'board',
  data: null,
  selectedEpisodeId: null,
  standingsView: 'both',
  chartEntity: 'teams',
  chartMode: 'cumulative',
  breakdownView: 'episode'
};

const chartState = {
  hidden: new Set(),
  activeIndex: null,
  geo: null,
  wrap: null,
  ro: null,
  raf: 0,
  touchPinned: false,
  observeBound: false,
  entity: 'teams',
  mode: 'cumulative'
};

/* ---------- small helpers ---------- */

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
const DECIMAL_FORMAT = new Intl.NumberFormat('en-GB', { maximumFractionDigits: 1 });
const DATE_FORMAT = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', year: 'numeric' });
const SHARE_FORMAT = new Intl.NumberFormat('en-GB', { maximumFractionDigits: 0 });

function formatPoints(value) {
  return POINT_FORMAT.format(num(value));
}

function formatDecimal(value) {
  return DECIMAL_FORMAT.format(num(value));
}

function formatShare(part, whole) {
  if (!whole) return '0%';
  return `${SHARE_FORMAT.format((part / whole) * 100)}%`;
}

function formatSigned(value) {
  const n = num(value);
  return n > 0 ? `+${formatPoints(n)}` : formatPoints(n);
}

function formatDate(iso) {
  if (!iso) return null;
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(String(iso));
  if (!match) return String(iso);
  const date = new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]));
  if (Number.isNaN(date.getTime())) return String(iso);
  return DATE_FORMAT.format(date);
}

function sortedEpisodes(state) {
  return [...state.episodes].sort((a, b) => a.number - b.number || a.id - b.id);
}

function hasAnyData(state) {
  return state.people.length > 0 || state.teams.length > 0 ||
    state.episodes.length > 0 || state.scores.length > 0;
}

function initials(name) {
  const parts = String(name == null ? '' : name).trim().split(/\s+/).filter(Boolean);
  if (!parts.length) return '?';
  const first = parts[0].charAt(0);
  const last = parts.length > 1 ? parts[parts.length - 1].charAt(0) : '';
  return (first + last).toUpperCase();
}

function prefersReducedMotion() {
  return Boolean(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
}

const CLOCK_FORMAT = new Intl.DateTimeFormat('en-GB', {
  hour: '2-digit', minute: '2-digit', second: '2-digit'
});

function formatClock(date) {
  return CLOCK_FORMAT.format(date || new Date());
}

/* ---------- photos + avatars ---------- */

function photoSrc(url) {
  const raw = String(url || '').trim();
  if (!raw) return '';
  const sep = raw.includes('?') ? '&' : '?';
  return `${raw}${sep}v=${PHOTO_VERSION}`;
}

function avatarMarkup(name, photoUrl, options = {}) {
  const team = Boolean(options.team);
  const large = Boolean(options.large);
  const color = options.color || (team ? '#e0b04a' : '#d7443e');
  const classes = ['avatar'];
  if (team) classes.push('avatar--team');
  if (photoUrl) classes.push('avatar--photo');
  if (large) classes.push('avatar--lg');
  const label = name || (team ? 'Team' : 'Contestant');
  if (photoUrl) {
    return `<span class="${classes.join(' ')}" style="--avatar-color:${esc(color)}" aria-hidden="true">` +
      `<img class="avatar-img" src="${esc(photoSrc(photoUrl))}" alt="${esc(label)}" loading="lazy" decoding="async"></span>`;
  }
  return `<span class="${classes.join(' ')}" style="--avatar-color:${esc(color)}" aria-hidden="true">${esc(initials(label))}</span>`;
}

function colorForIndex(index) {
  return PALETTE[((index % PALETTE.length) + PALETTE.length) % PALETTE.length];
}

function dashForIndex(index) {
  if (index < PALETTE.length) return '';
  return DASHES[(Math.floor(index / PALETTE.length) - 1) % DASHES.length];
}

function personColor(state, personId) {
  const index = state.people.findIndex((person) => person.id === personId);
  return colorForIndex(index >= 0 ? index : 0);
}

function teamColor(state, teamId) {
  const index = state.teams.findIndex((team) => team.id === teamId);
  return colorForIndex(index >= 0 ? index : 0);
}

function teamForPerson(state, personId) {
  return state.teams.find((team) => team.memberIds.includes(personId)) || null;
}

function membersOf(state, team) {
  if (!team) return [];
  return team.memberIds
    .map((id) => state.people.find((person) => person.id === id))
    .filter(Boolean);
}

/* ---------- state normalisation ---------- */

function normalizePointsMap(raw) {
  const points = {};
  if (!raw || typeof raw !== 'object') return points;
  for (const key of Object.keys(raw)) {
    const id = Number(key);
    if (Number.isFinite(id)) points[String(id)] = num(raw[key]);
  }
  return points;
}

function computeRanked(entries, valueKey) {
  let rank = 0;
  let previous = null;
  entries.forEach((entry, index) => {
    const value = entry[valueKey];
    if (previous === null || value !== previous) rank = index + 1;
    previous = value;
    entry.rank = rank;
  });
  return entries;
}

function emptyRecord() {
  return { episodesScored: 0, firsts: 0, currentStreak: 0, bestStreak: 0 };
}

/* Turns one row per episode into the secondary record shown on the board:
   episodes scored, episode wins, the current run of scoring episodes and the
   best run on record. Everything is derived from the public scores. */
function recordStats(rowsById) {
  const stats = new Map();
  for (const [id, rows] of rowsById) {
    const played = rows.filter((row) => row.seen);
    const record = emptyRecord();
    record.episodesScored = played.length;

    const bestPoints = played.reduce((max, row) => Math.max(max, row.points), 0);
    if (bestPoints > 0) {
      record.firsts = played.filter((row) => row.points === bestPoints).length;
    }

    for (let index = rows.length - 1; index >= 0; index -= 1) {
      if (rows[index].seen && rows[index].points > 0) record.currentStreak += 1;
      else break;
    }

    let run = 0;
    for (const row of rows) {
      if (row.seen && row.points > 0) {
        run += 1;
        record.bestStreak = Math.max(record.bestStreak, run);
      } else {
        run = 0;
      }
    }

    stats.set(id, record);
  }
  return stats;
}

function deriveFromScores(people, teams, episodes, scores) {
  const membersByTeam = new Map();
  const teamsByPerson = new Map();
  for (const team of teams) {
    membersByTeam.set(team.id, team.memberIds.slice());
    for (const personId of team.memberIds) {
      if (!teamsByPerson.has(personId)) teamsByPerson.set(personId, []);
      teamsByPerson.get(personId).push(team.id);
    }
  }

  const personPoints = new Map();
  const teamDirect = new Map();
  const teamMember = new Map();
  for (const person of people) personPoints.set(person.id, 0);
  for (const team of teams) {
    teamDirect.set(team.id, 0);
    teamMember.set(team.id, 0);
  }

  for (const score of scores) {
    if (score.teamId != null && membersByTeam.has(score.teamId)) {
      teamDirect.set(score.teamId, teamDirect.get(score.teamId) + score.points);
      for (const personId of membersByTeam.get(score.teamId)) {
        if (personPoints.has(personId)) personPoints.set(personId, personPoints.get(personId) + score.points);
      }
    } else if (score.personId != null && personPoints.has(score.personId)) {
      personPoints.set(score.personId, personPoints.get(score.personId) + score.points);
      for (const teamId of teamsByPerson.get(score.personId) || []) {
        teamMember.set(teamId, teamMember.get(teamId) + score.points);
      }
    }
  }

  const individuals = computeRanked(
    people.map((person) => ({
      id: person.id,
      personId: person.id,
      name: person.name,
      points: personPoints.get(person.id) || 0,
      rank: 0
    })).sort((a, b) => b.points - a.points || a.name.localeCompare(b.name)),
    'points'
  );

  const teamEntries = computeRanked(
    teams.map((team) => {
      const direct = teamDirect.get(team.id) || 0;
      const member = teamMember.get(team.id) || 0;
      return {
        id: team.id,
        teamId: team.id,
        name: team.name,
        memberIds: team.memberIds.slice(),
        points: direct,
        memberPoints: member,
        totalPoints: direct + member,
        rank: 0
      };
    }).sort((a, b) =>
      b.totalPoints - a.totalPoints || b.points - a.points || a.name.localeCompare(b.name)
    ),
    'totalPoints'
  );

  const orderedEpisodes = [...episodes].sort((a, b) => a.number - b.number || a.id - b.id);
  const byEpisode = new Map();
  for (const score of scores) {
    if (!byEpisode.has(score.episodeId)) byEpisode.set(score.episodeId, []);
    byEpisode.get(score.episodeId).push(score);
  }

  const cumulativePerson = new Map(people.map((person) => [person.id, 0]));
  const cumulativeTeam = new Map(teams.map((team) => [team.id, 0]));

  const series = [];
  const teamSeries = [];
  const episodeDistribution = [];
  const teamEpisodeDistribution = [];
  const personRecord = new Map(people.map((person) => [person.id, []]));
  const teamRecord = new Map(teams.map((team) => [team.id, []]));

  for (const episode of orderedEpisodes) {
    const personEp = new Map(people.map((person) => [person.id, 0]));
    const teamEp = new Map(teams.map((team) => [team.id, 0]));
    const personSeen = new Set();
    const teamSeen = new Set();

    for (const score of byEpisode.get(episode.id) || []) {
      if (score.teamId != null && membersByTeam.has(score.teamId)) {
        teamEp.set(score.teamId, teamEp.get(score.teamId) + score.points);
        teamSeen.add(score.teamId);
        for (const personId of membersByTeam.get(score.teamId)) {
          if (personEp.has(personId)) {
            personEp.set(personId, personEp.get(personId) + score.points);
            personSeen.add(personId);
          }
        }
      } else if (score.personId != null && personEp.has(score.personId)) {
        personEp.set(score.personId, personEp.get(score.personId) + score.points);
        personSeen.add(score.personId);
        for (const teamId of teamsByPerson.get(score.personId) || []) {
          if (teamEp.has(teamId)) {
            teamEp.set(teamId, teamEp.get(teamId) + score.points);
            teamSeen.add(teamId);
          }
        }
      }
    }

    const personDistribution = {};
    for (const person of people) {
      const gained = personEp.get(person.id) || 0;
      cumulativePerson.set(person.id, (cumulativePerson.get(person.id) || 0) + gained);
      personDistribution[String(person.id)] = gained;
      personRecord.get(person.id).push({
        episodeId: episode.id,
        points: gained,
        seen: personSeen.has(person.id)
      });
    }
    const personCumulative = {};
    for (const person of people) {
      personCumulative[String(person.id)] = cumulativePerson.get(person.id) || 0;
    }

    const teamDistribution = {};
    for (const team of teams) {
      const gained = teamEp.get(team.id) || 0;
      cumulativeTeam.set(team.id, (cumulativeTeam.get(team.id) || 0) + gained);
      teamDistribution[String(team.id)] = gained;
      teamRecord.get(team.id).push({
        episodeId: episode.id,
        points: gained,
        seen: teamSeen.has(team.id)
      });
    }
    const teamCumulative = {};
    for (const team of teams) {
      teamCumulative[String(team.id)] = cumulativeTeam.get(team.id) || 0;
    }

    const meta = {
      episodeId: episode.id,
      episodeNumber: episode.number,
      episodeName: episode.name,
      number: episode.number,
      name: episode.name
    };
    series.push({ ...meta, points: personCumulative });
    episodeDistribution.push({ ...meta, points: personDistribution });
    teamSeries.push({ ...meta, points: teamCumulative });
    teamEpisodeDistribution.push({ ...meta, points: teamDistribution });
  }

  const personStats = recordStats(personRecord);
  const teamStats = recordStats(teamRecord);
  for (const entry of individuals) {
    Object.assign(entry, personStats.get(entry.personId) || emptyRecord());
  }
  for (const entry of teamEntries) {
    Object.assign(entry, teamStats.get(entry.teamId) || emptyRecord());
  }

  return {
    leaderboard: { individuals, teams: teamEntries },
    series,
    teamSeries,
    episodeDistribution,
    teamEpisodeDistribution
  };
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
          ? episode.tasks.filter(Boolean).map((task, index) => ({
              id: num(task.id),
              episodeId: task.episodeId == null ? num(episode.id) : num(task.episodeId),
              title: String(task.title == null ? '' : task.title),
              order: index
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

  const derived = deriveFromScores(people, teams, episodes, scores);
  mergeServerLeaderboard(derived.leaderboard, source.leaderboard);

  return {
    people,
    teams,
    episodes,
    scores,
    leaderboard: derived.leaderboard,
    series: derived.series,
    teamSeries: derived.teamSeries,
    episodeDistribution: derived.episodeDistribution,
    teamEpisodeDistribution: derived.teamEpisodeDistribution
  };
}

/* The server is the source of truth for ordering (it owns the tie-break
   setting) and for the record fields when it sends them. Everything it does
   not send stays as derived from the scores. */
function mergeServerLeaderboard(leaderboard, raw) {
  const source = raw && typeof raw === 'object' ? raw : {};
  const apply = (list, rawList, idKey) => {
    if (!Array.isArray(rawList)) return;

    const rawById = new Map();
    const order = new Map();
    rawList.forEach((entry, index) => {
      if (!entry || typeof entry !== 'object') return;
      const id = num(entry[idKey]);
      if (!Number.isFinite(id)) return;
      rawById.set(id, entry);
      if (!order.has(id)) order.set(id, index);
    });

    for (const entry of list) {
      const serverEntry = rawById.get(entry[idKey]);
      if (!serverEntry) continue;
      for (const key of ['firsts', 'currentStreak', 'episodesScored', 'bestStreak']) {
        if (serverEntry[key] == null) continue;
        const value = Number(serverEntry[key]);
        if (Number.isFinite(value)) entry[key] = value;
      }
    }

    if (!list.length || list.some((entry) => !order.has(entry[idKey]))) return;
    list.sort((a, b) => order.get(a[idKey]) - order.get(b[idKey]));
    computeRanked(list, list[0].totalPoints != null ? 'totalPoints' : 'points');
  };

  apply(leaderboard.individuals, source.individuals, 'personId');
  apply(leaderboard.teams, source.teams, 'teamId');
}

/* ---------- render: hero + page ---------- */

function renderHeroStats(state) {
  const list = document.getElementById('hero-stats');
  if (!list) return;

  if (!hasAnyData(state)) {
    list.hidden = true;
    list.innerHTML = '';
    return;
  }

  const taskCount = state.episodes.reduce((total, episode) => total + episode.tasks.length, 0);
  const played = state.episodes
    .map((episode) => episode.playedOn)
    .filter(Boolean)
    .sort();
  const lastPlayed = played.length ? formatDate(played[played.length - 1]) : null;

  const leadingTeam = state.leaderboard.teams[0] || null;
  const topPerson = state.leaderboard.individuals[0] || null;
  const topTeam = topPerson ? teamForPerson(state, topPerson.personId) : null;
  const leadingMembers = leadingTeam
    ? membersOf(state, state.teams.find((team) => team.id === leadingTeam.teamId)).map((person) => person.name)
    : [];

  const stats = [
    {
      value: leadingTeam ? leadingTeam.name : '—',
      label: leadingTeam ? `Leading team · ${formatPoints(leadingTeam.totalPoints)} pts` : 'Leading team',
      sub: leadingMembers.length ? leadingMembers.join(' · ') : 'No members assigned',
      wide: true
    },
    {
      value: topPerson ? topPerson.name : '—',
      label: topPerson ? `Top contestant · ${formatPoints(topPerson.points)} pts` : 'Top contestant',
      sub: topTeam ? topTeam.name : `${state.teams.length} teams · ${state.people.length} contestants`
    },
    {
      value: String(state.episodes.length),
      label: 'Episodes',
      sub: lastPlayed ? `Last played ${lastPlayed}` : 'No dates recorded'
    },
    {
      value: String(taskCount),
      label: 'Tasks',
      sub: `${state.teams.length} teams · ${state.people.length} contestants`
    }
  ];

  list.innerHTML = stats.map((stat) => (
    `<li class="stat${stat.wide ? ' stat--wide' : ''}">
      <span class="stat__value">${esc(stat.value)}</span>
      <span class="stat__label">${esc(stat.label)}</span>
      <span class="stat__sub">${esc(stat.sub)}</span>
    </li>`
  )).join('');
  list.hidden = false;
}

function renderEmptyState() {
  return `
    <div class="panel empty-state">
      <div class="empty-state__art" aria-hidden="true">
        <svg viewBox="0 0 120 120" fill="none" focusable="false">
          <circle cx="60" cy="60" r="48" stroke="currentColor" stroke-width="1" stroke-dasharray="1 6" opacity=".55"></circle>
          <g stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
            <path d="M46 36h28v13c0 10-6 16-14 16s-14-6-14-16V36Z"></path>
            <path d="M46 40H37c0 9 4 14 11 16"></path>
            <path d="M74 40h9c0 9-4 14-11 16"></path>
            <path d="M60 65v10"></path>
            <path d="M51 81h18l3 5H48l3-5Z"></path>
            <path d="M54 86l-1 5m13-5 1 5"></path>
          </g>
          <path d="m60 20 1.8 3.7 4 .6-2.9 2.9.7 4-3.6-2-3.6 2 .7-4-2.9-2.9 4-.6Z" fill="currentColor" opacity=".8"></path>
        </svg>
      </div>
      <h2>The stage is empty</h2>
      <p>No cast, no episodes, no points. A clean slate is a terrible thing to waste.</p>
      <ol class="steps">
        <li><span class="n">1</span><span>Add the cast — people, then teams, because every player belongs to one.</span></li>
        <li><span class="n">2</span><span>Create an episode and give it a few tasks.</span></li>
        <li><span class="n">3</span><span>Upload the scores for that episode, or paste a CSV.</span></li>
      </ol>
      <div class="cta-row">
        <a class="btn" href="/admin">Open the admin console</a>
      </div>
      <p class="hint" style="margin-top:18px">Team scores also count towards every member’s individual total.</p>
    </div>
  `;
}

function render() {
  const state = pageState.data;
  if (!state) return;

  renderHeroStats(state);

  const dashboard = document.getElementById('dashboard');
  if (!dashboard) return;

  if (!hasAnyData(state)) {
    dashboard.innerHTML = renderEmptyState();
    return;
  }

  ensureSelectedEpisode(state);

  dashboard.innerHTML = `
    ${renderStandingsSection(state)}
    <div id="chart-host">${renderChartSection(state)}</div>
    <div id="breakdown-host">${renderBreakdownSection(state)}</div>
  `;

  bindStandings();
  const chartReady = initChart(state);
  bindBreakdown();
  if (chartReady) {
    requestAnimationFrame(() => {
      drawChart(state);
      updateDistributionSummary(state);
    });
  }
  renderBreakdown(state);
}

/* ---------- render: standings ---------- */

function segmentedControl(label, buttons) {
  return `<div class="seg" role="group" aria-label="${esc(label)}">
    ${buttons.map((button) => `
      <button type="button" class="seg__btn" data-${esc(button.group)}="${esc(button.value)}"
              aria-pressed="${button.active ? 'true' : 'false'}">${esc(button.label)}</button>
    `).join('')}
  </div>`;
}

function renderStandingsSection(state) {
  const note = state.scores.length
    ? 'Every player belongs to a team. Team cards gather each roster; the individual table follows underneath.'
    : 'No points have been awarded yet — the board is warming up.';

  const buttons = [
    { group: 'standings-view', value: 'both', label: 'Teams & Players', active: pageState.standingsView === 'both' },
    { group: 'standings-view', value: 'teams', label: 'Teams Only', active: pageState.standingsView === 'teams' },
    { group: 'standings-view', value: 'individuals', label: 'Individual Standings', active: pageState.standingsView === 'individuals' }
  ];

  return `
    <section class="section section--standings" aria-labelledby="standings-title">
      <div class="section-head">
        <div>
          <p class="eyebrow">01 · Standings</p>
          <h2 id="standings-title">Team standings</h2>
        </div>
        <p class="section-note">${esc(note)}</p>
      </div>
      <div class="panel standings-panel">
        <div class="panel-bar">
          ${segmentedControl('Standings view', buttons)}
          <p class="panel-bar__note" id="standings-note">${esc(standingsNote(state))}</p>
        </div>
        <div id="standings-body">${renderStandingsBody(state)}</div>
      </div>
    </section>
  `;
}

function standingsNote(state) {
  if (pageState.standingsView === 'teams') return 'Team totals combine team scores and every member’s own points.';
  if (pageState.standingsView === 'individuals') return 'Individual totals include points earned by their team.';
  return `${state.teams.length} ${state.teams.length === 1 ? 'team' : 'teams'} · ${state.people.length} ${state.people.length === 1 ? 'contestant' : 'contestants'}`;
}

function renderStandingsBody(state) {
  if (!state.teams.length && !state.people.length) {
    return '<div class="empty-inline"><strong>No cast yet.</strong> Add contestants and teams in the <a href="/admin">admin console</a>.</div>';
  }

  const teams = state.leaderboard.teams;
  const people = state.leaderboard.individuals;

  if (pageState.standingsView === 'teams') {
    return teams.length
      ? renderTeamBoard(state)
      : '<div class="empty-inline">No teams yet. Every player needs a team before the team table fills.</div>';
  }

  if (pageState.standingsView === 'individuals') {
    return people.length
      ? renderIndividualBoard(state)
      : '<div class="empty-inline">No contestants yet. Add the cast in the <a href="/admin">admin console</a>.</div>';
  }

  const teamPart = teams.length
    ? renderTeamBoard(state)
    : '<div class="empty-inline">No teams yet.</div>';
  const peoplePart = people.length
    ? `<div class="standings-divider"><span>Individual standings</span></div>${renderIndividualBoard(state)}`
    : '';

  return `${teamPart}${peoplePart}`;
}

function teamEpisodeGain(state, teamId) {
  const rows = [...state.teamEpisodeDistribution].sort((a, b) => a.episodeNumber - b.episodeNumber);
  for (let index = rows.length - 1; index >= 0; index -= 1) {
    const value = num(rows[index].points[String(teamId)]);
    if (value !== 0) return { value, episodeNumber: rows[index].episodeNumber };
  }
  return null;
}

function scoredEpisodeCount(state) {
  return state.episodes.filter((episode) =>
    state.scores.some((score) => score.episodeId === episode.id)
  ).length;
}

/* One restrained line of secondary numbers: appearances, wins, the current
   run, and the best run only when it beats the current one. */
function recordLine(entry, options = {}) {
  const scored = num(entry.episodesScored);
  const firsts = num(entry.firsts);
  const streak = num(entry.currentStreak);
  const best = num(entry.bestStreak);
  if (!scored && !firsts && !streak) return '';

  const parts = [];
  if (scored) parts.push(`<span><b>${scored}</b> ${scored === 1 ? 'episode' : 'episodes'}</span>`);
  if (firsts) parts.push(`<span><b>${firsts}</b> ${firsts === 1 ? 'win' : 'wins'}</span>`);
  if (streak > 1) parts.push(`<span class="record__streak"><b>${streak}</b> in a row</span>`);
  if (best > streak && best > 1) parts.push(`<span class="record__best">best ${best}</span>`);

  const classes = ['record'];
  if (options.cream) classes.push('record--cream');
  return `<p class="${classes.join(' ')}" aria-label="Record">${parts.join(' <span aria-hidden="true">·</span> ')}</p>`;
}

function renderTeamBoard(state) {
  const entries = state.leaderboard.teams;
  const personPoints = new Map(state.leaderboard.individuals.map((entry) => [entry.personId, entry.points]));
  const teamById = new Map(state.teams.map((team) => [team.id, team]));
  const counts = new Map();
  for (const entry of entries) {
    counts.set(entry.totalPoints, (counts.get(entry.totalPoints) || 0) + 1);
  }

  const maxPoints = Math.max(0, ...entries.map((entry) => entry.totalPoints));
  const scale = Math.max(1, maxPoints);
  const scoredCount = scoredEpisodeCount(state);

  let rank = 0;
  let previous = null;

  const cards = entries.map((entry, index) => {
    if (previous === null || entry.totalPoints !== previous) rank = index + 1;
    previous = entry.totalPoints;

    const team = teamById.get(entry.teamId) || { id: entry.teamId, name: entry.name, memberIds: entry.memberIds || [], photoUrl: '' };
    const members = membersOf(state, team);
    const tied = (counts.get(entry.totalPoints) || 0) > 1;
    const champion = state.scores.length > 0 && maxPoints > 0 && entry.totalPoints === maxPoints;
    const width = entry.totalPoints !== 0 ? Math.max(2, (Math.abs(entry.totalPoints) / scale) * 100) : 0;
    const average = scoredCount ? entry.totalPoints / scoredCount : 0;
    const gain = teamEpisodeGain(state, entry.teamId);
    const name = entry.name || 'Unnamed team';
    const memberPills = members.length
      ? `<ul class="member-list">${members.map((person) => `
          <li class="member-row">
            <button type="button" class="row-open" data-profile-person="${person.id}"
                    aria-label="Open profile for ${esc(person.name || 'Unnamed contestant')}"></button>
            ${avatarMarkup(person.name, person.photoUrl, { color: personColor(state, person.id) })}
            <span class="member-row__name">${esc(person.name || 'Unnamed contestant')}</span>
            <span class="member-row__pts">${formatPoints(personPoints.get(person.id) || 0)}<small> pts</small></span>
          </li>
        `).join('')}</ul>`
      : '<p class="member-empty">No members assigned.</p>';

    return `
      <article class="team-card team-card--rich${champion ? ' is-winner' : ''}${entry.totalPoints < 0 ? ' is-negative' : ''}">
        <div class="team-card__head">
          <span class="rank-badge${champion ? ' rank-badge--first' : ''}${tied ? ' rank-badge--tied' : ''}" aria-hidden="true">${rank}${tied ? '=' : ''}</span>
          <span class="sr-only">Rank ${rank}${tied ? ', tied' : ''}.</span>
          ${avatarMarkup(name, team.photoUrl, { team: true, large: true, color: teamColor(state, entry.teamId) })}
          <div class="team-card__identity">
            <h3 class="team-name">${esc(name)}</h3>
            <p class="team-card__members">${esc(members.length ? members.map((person) => person.name).join(' · ') : 'No members assigned')}</p>
          </div>
          <div class="team-card__score">
            <span class="team-card__points">${formatPoints(entry.totalPoints)}</span>
            <span class="team-card__points-label">total pts</span>
          </div>
          ${champion ? '<span class="badge-leader">Leading</span>' : ''}
        </div>

        <div class="team-card__metrics">
          <span class="metric"><b>${formatPoints(entry.points)}</b> team</span>
          <span class="metric"><b>${formatPoints(entry.memberPoints)}</b> players</span>
          <span class="metric"><b>${formatDecimal(average)}</b> avg / ep</span>
          <span class="metric">${gain ? `<b>${formatSigned(gain.value)}</b> E${esc(gain.episodeNumber)}` : '<b>—</b> no points yet'}</span>
        </div>
        ${recordLine(entry, { cream: true })}

        <div class="rank-bar" aria-hidden="true"><div class="rank-bar__fill" style="width:${width.toFixed(2)}%"></div></div>
        ${memberPills}
      </article>
    `;
  }).join('');

  return `<div class="team-board">${cards}</div>`;
}

function renderIndividualBoard(state) {
  const entries = state.leaderboard.individuals;
  const counts = new Map();
  for (const entry of entries) {
    counts.set(entry.points, (counts.get(entry.points) || 0) + 1);
  }

  const maxPoints = Math.max(0, ...entries.map((entry) => entry.points));
  const scale = Math.max(1, maxPoints);
  const latestDistribution = [...state.episodeDistribution].sort((a, b) => a.episodeNumber - b.episodeNumber);

  let rank = 0;
  let previous = null;

  return `<ol class="rank-list rank-list--rich">${entries.map((entry, index) => {
    if (previous === null || entry.points !== previous) rank = index + 1;
    previous = entry.points;

    const tied = (counts.get(entry.points) || 0) > 1;
    const winner = state.scores.length > 0 && maxPoints > 0 && entry.points === maxPoints;
    const width = entry.points !== 0 ? Math.max(2, (Math.abs(entry.points) / scale) * 100) : 0;
    const person = state.people.find((item) => item.id === entry.personId);
    const name = entry.name || 'Unnamed contestant';
    const team = teamForPerson(state, entry.personId);
    const pills = latestDistribution.map((episode) => {
      const value = num(episode.points[String(entry.personId)]);
      return `<span class="ep-pill${value === 0 ? ' is-zero' : ''}"><span>E${esc(episode.episodeNumber)}</span><b>${formatPoints(value)}</b></span>`;
    }).join('');

    return `
      <li class="rank-row rank-row--rich${winner ? ' is-winner' : ''}${entry.points < 0 ? ' is-negative' : ''}">
        <button type="button" class="row-open" data-profile-person="${entry.personId}"
                aria-label="Open profile for ${esc(name)}"></button>
        <span class="rank-num" aria-hidden="true">${rank}${tied ? '=' : ''}</span>
        <span class="sr-only">Rank ${rank}${tied ? ', tied' : ''}.</span>
        <div class="rank-body">
          <div class="rank-name">
            ${avatarMarkup(name, person ? person.photoUrl : '', { color: personColor(state, entry.personId) })}
            <span>${esc(name)}</span>
            ${winner ? `<span class="badge-leader">${tied ? 'Joint leader' : 'Leader'}</span>` : ''}
            ${team ? `<span class="team-badge">${esc(team.name)}</span>` : '<span class="team-badge team-badge--none">No team</span>'}
          </div>
          ${latestDistribution.length ? `<div class="ep-pills" aria-label="Points by episode">${pills}</div>` : ''}
          ${recordLine(entry)}
          <div class="rank-bar" aria-hidden="true"><div class="rank-bar__fill" style="width:${width.toFixed(2)}%"></div></div>
        </div>
        <div class="rank-points">${formatPoints(entry.points)}<small>pts</small></div>
      </li>
    `;
  }).join('')}</ol>`;
}

function bindStandings() {
  const body = document.getElementById('standings-body');
  const note = document.getElementById('standings-note');
  if (!body) return;

  document.querySelectorAll('[data-standings-view]').forEach((button) => {
    button.addEventListener('click', () => {
      const view = button.dataset.standingsView;
      if (!['both', 'teams', 'individuals'].includes(view)) return;
      pageState.standingsView = view;
      document.querySelectorAll('[data-standings-view]').forEach((item) => {
        item.setAttribute('aria-pressed', item.dataset.standingsView === view ? 'true' : 'false');
      });
      body.innerHTML = renderStandingsBody(pageState.data);
      if (note) note.textContent = standingsNote(pageState.data);
    });
  });
}

/* ---------- chart data ---------- */

function chartEntityList(state) {
  if (chartState.entity === 'people') {
    return state.leaderboard.individuals.map((entry) => ({
      key: `person:${entry.personId}`,
      id: entry.personId,
      kind: 'person',
      name: entry.name || 'Unnamed contestant',
      total: entry.points
    }));
  }
  return state.leaderboard.teams.map((entry) => ({
    key: `team:${entry.teamId}`,
    id: entry.teamId,
    kind: 'team',
    name: entry.name || 'Unnamed team',
    total: entry.totalPoints
  }));
}

function chartSeriesSource(state) {
  return chartState.entity === 'people' ? state.series : state.teamSeries;
}

function chartDistributionSource(state) {
  return chartState.entity === 'people' ? state.episodeDistribution : state.teamEpisodeDistribution;
}

function chartTotalFor(entity, mode, seriesRows, distributionRows) {
  if (mode === 'distribution') {
    return distributionRows.reduce((total, row) => total + num(row.points[String(entity.id)]), 0);
  }
  if (!seriesRows.length) return 0;
  const last = seriesRows[seriesRows.length - 1];
  return num(last.points[String(entity.id)]);
}

function buildChartData(state, mode) {
  const source = mode === 'distribution' ? chartDistributionSource(state) : chartSeriesSource(state);
  const episodes = [...source]
    .sort((a, b) => num(a.episodeNumber) - num(b.episodeNumber) || num(a.episodeId) - num(b.episodeId))
    .map((row) => ({ id: row.episodeId, number: row.episodeNumber, name: row.episodeName, points: row.points }));

  const entities = chartEntityList(state);
  const series = entities.map((entity, index) => ({
    key: entity.key,
    id: entity.id,
    kind: entity.kind,
    name: entity.name,
    color: colorForIndex(index),
    dash: dashForIndex(index),
    values: episodes.map((episode) => num(episode.points ? episode.points[String(entity.id)] : 0))
  }));

  return { episodes, series, entities };
}

/* ---------- render: chart shell ---------- */

function renderLegendItems(state) {
  const cards = buildChartData(state, chartState.mode).entities;
  const rows = chartState.mode === 'distribution' ? chartDistributionSource(state) : chartSeriesSource(state);
  const sortedRows = [...rows].sort((a, b) => num(a.episodeNumber) - num(b.episodeNumber));

  const items = cards.map((entity, index) => ({ entity, index, total: chartTotalFor(entity, chartState.mode, sortedRows, chartDistributionSource(state)) }))
    .sort((a, b) => b.total - a.total || a.entity.name.localeCompare(b.entity.name));

  return items.map(({ entity, index, total }) => {
    const color = colorForIndex(index);
    const dash = dashForIndex(index);
    const swatchStyle = dash
      ? `background:repeating-linear-gradient(90deg, ${color} 0 4px, transparent 4px 6px)`
      : `background:${color}`;
    return `
      <button type="button" class="legend-item" data-key="${esc(entity.key)}" aria-pressed="true"
              aria-label="${esc(entity.name)}: ${formatPoints(total)} points">
        <span class="legend-swatch" style="${swatchStyle}" aria-hidden="true"></span>
        <span class="legend-name" title="${esc(entity.name)}">${esc(entity.name)}</span>
        <span class="legend-total">${formatPoints(total)}</span>
      </button>
    `;
  }).join('') + '<button type="button" class="legend-reset" id="legend-reset" hidden>Show all</button>';
}

function chartTable(state) {
  const rows = chartState.mode === 'distribution' ? chartDistributionSource(state) : chartSeriesSource(state);
  const episodes = [...rows].sort((a, b) => num(a.episodeNumber) - num(b.episodeNumber));
  const entities = chartEntityList(state);
  const header = entities.map((entity) => `<th scope="col">${esc(entity.name)}</th>`).join('');
  const body = episodes.map((episode) => {
    const cells = entities.map((entity) => `<td>${formatPoints(num(episode.points[String(entity.id)]))}</td>`).join('');
    return `<tr><th scope="row">Episode ${esc(episode.episodeNumber)}${episode.episodeName ? `: ${esc(episode.episodeName)}` : ''}</th>${cells}</tr>`;
  }).join('');

  const caption = chartState.mode === 'distribution' ? 'Points earned in each episode' : 'Cumulative points by episode';
  return `<table><caption>${caption}</caption><thead><tr><th scope="col">Episode</th>${header}</tr></thead><tbody>${body}</tbody></table>`;
}

function renderChartSection(state) {
  chartState.entity = pageState.chartEntity === 'people' ? 'people' : 'teams';
  chartState.mode = pageState.chartMode === 'distribution' ? 'distribution' : 'cumulative';

  const entities = chartState.entity === 'people' ? state.people : state.teams;
  const canChart = entities.length > 0 && state.episodes.length > 0;
  let body;

  if (!canChart) {
    let message;
    if (!state.episodes.length) {
      message = 'The chart draws itself once there is an episode.';
    } else if (!entities.length) {
      message = chartState.entity === 'people' ? 'Add contestants to start the race.' : 'Add teams to see the team race.';
    } else {
      message = 'Cumulative totals will appear here once scores are recorded.';
    }
    body = `<p class="empty-inline">${esc(message)} <a href="/admin">Open the admin console</a>.</p>`;
  } else {
    body = `
      <div class="legend" id="chart-legend" aria-label="Toggle lines and bars"></div>
      <div class="chart-wrap" id="chart-wrap" tabindex="0" role="group"
           aria-label="Cumulative points by episode"
           aria-describedby="chart-help"></div>
      <p class="chart-help" id="chart-help">Hover or tap the chart — or focus it and use ← and → — to read every total. Select a name in the legend to hide or show its line.</p>
      <p class="chart-note" id="chart-note" hidden></p>
      <div id="distribution-summary"></div>
      <div class="sr-only" id="chart-table">${chartTable(state)}</div>
    `;
  }

  const entityButtons = [
    { group: 'chart-entity', value: 'teams', label: 'By Team', active: chartState.entity === 'teams' },
    { group: 'chart-entity', value: 'people', label: 'By Contestant', active: chartState.entity === 'people' }
  ];
  const modeButtons = [
    { group: 'chart-mode', value: 'cumulative', label: 'Cumulative Standings Over Time', active: chartState.mode === 'cumulative' },
    { group: 'chart-mode', value: 'distribution', label: 'Point Distribution Per Episode', active: chartState.mode === 'distribution' }
  ];

  return `
    <section class="section section--chart" aria-labelledby="chart-title">
      <div class="section-head section-head--stacked">
        <div>
          <p class="eyebrow">02 · Progression</p>
          <h2 id="chart-title">The longer game</h2>
        </div>
        <div class="chart-controls">
          ${segmentedControl('Chart entity', entityButtons)}
          ${segmentedControl('Chart mode', modeButtons)}
        </div>
      </div>
      <div class="panel chart-panel">${body}</div>
    </section>
  `;
}

/* ---------- chart drawing ---------- */

function niceTicks(min, max) {
  const span = max - min || 1;
  const rough = span / 5;
  const magnitude = Math.pow(10, Math.floor(Math.log10(rough)));
  const normalized = rough / magnitude;
  let step = normalized <= 1 ? 1 : normalized <= 2 ? 2 : normalized <= 5 ? 5 : 10;
  step = Math.max(1, Math.round(step * magnitude));

  let lo = Math.floor(min / step) * step;
  let hi = Math.ceil(max / step) * step;
  if (hi === lo) hi = lo + step;

  const ticks = [];
  for (let value = lo; value <= hi + 1e-9; value += step) ticks.push(value);
  return { lo, hi, steps: ticks };
}

function drawChart(state) {
  const wrap = chartState.wrap;
  if (!wrap) return;

  const width = Math.round(wrap.clientWidth);
  const height = Math.round(wrap.clientHeight);
  if (width < 120 || height < 120) return;

  const { episodes, series } = buildChartData(state, chartState.mode);
  if (!episodes.length || !series.length) return;

  if (chartState.mode === 'distribution') {
    drawBarChart(state, wrap, width, height, episodes, series);
  } else {
    drawLineChart(state, wrap, width, height, episodes, series);
  }
}

function chartGeometry(width, height, episodes) {
  const margin = { top: 16, right: 16, bottom: 30, left: width < 360 ? 32 : 42 };
  const plotW = Math.max(40, width - margin.left - margin.right);
  const plotH = Math.max(40, height - margin.top - margin.bottom);
  const x = (index) => episodes.length === 1
    ? margin.left + plotW / 2
    : margin.left + (index / (episodes.length - 1)) * plotW;
  return { margin, plotW, plotH, x };
}

function chartDomain(series) {
  let min = 0;
  let max = 0;
  for (const entry of series) {
    for (const value of entry.values) {
      if (value < min) min = value;
      if (value > max) max = value;
    }
  }
  if (min === max) max = min + 1;
  return niceTicks(min, max);
}

function axisAndLabels(parts, width, height, episodes, margin, plotW, baseline, y, domain) {
  for (const tick of domain.steps) {
    const yy = y(tick);
    const zero = tick === 0;
    parts.push(`<line class="grid-line${zero ? ' grid-line--zero' : ''}" x1="${margin.left}" x2="${margin.left + plotW}" y1="${yy.toFixed(1)}" y2="${yy.toFixed(1)}"></line>`);
    parts.push(`<text class="axis-text" x="${margin.left - 8}" y="${(yy + 3.5).toFixed(1)}" text-anchor="end">${esc(formatPoints(tick))}</text>`);
  }

  const maxLabels = Math.max(2, Math.floor(plotW / 46));
  const labelStep = Math.ceil(episodes.length / maxLabels);
  const labelIndices = [];
  for (let index = 0; index < episodes.length; index += labelStep) labelIndices.push(index);
  const lastIndex = episodes.length - 1;
  if (labelIndices[labelIndices.length - 1] !== lastIndex) {
    if (lastIndex - labelIndices[labelIndices.length - 1] >= labelStep) labelIndices.push(lastIndex);
    else labelIndices[labelIndices.length - 1] = lastIndex;
  }

  parts.push(`<line class="grid-line" x1="${margin.left}" x2="${margin.left + plotW}" y1="${baseline}" y2="${baseline}"></line>`);
  const center = (index) => episodes.length === 1
    ? margin.left + plotW / 2
    : margin.left + (index / (episodes.length - 1)) * plotW;
  for (const index of labelIndices) {
    parts.push(`<text class="axis-text" x="${center(index).toFixed(1)}" y="${height - 10}" text-anchor="middle">E${esc(episodes[index].number)}</text>`);
  }
}

function drawLineChart(state, wrap, width, height, episodes, series) {
  const { margin, plotW, plotH, x } = chartGeometry(width, height, episodes);
  const domain = chartDomain(series);
  const { lo, hi } = domain;
  const y = (value) => margin.top + ((hi - value) / (hi - lo)) * plotH;
  const baseline = margin.top + plotH;
  const visible = series.filter((entry) => !chartState.hidden.has(entry.key));

  const parts = [];
  parts.push(`<svg viewBox="0 0 ${width} ${height}" width="100%" height="100%" role="presentation" focusable="false">`);
  axisAndLabels(parts, width, height, episodes, margin, plotW, baseline, y, domain);

  for (const entry of visible) {
    const path = entry.values.map((value, index) =>
      `${index === 0 ? 'M' : 'L'}${x(index).toFixed(1)},${y(value).toFixed(1)}`
    ).join(' ');
    const dashAttr = entry.dash ? ` stroke-dasharray="${entry.dash}"` : '';
    parts.push(`<path class="series-line" data-key="${esc(entry.key)}" d="${path}" fill="none" stroke="${entry.color}" stroke-width="2.25" stroke-linecap="round" stroke-linejoin="round"${dashAttr}></path>`);
  }

  if (episodes.length === 1) {
    for (const entry of visible) {
      parts.push(`<circle cx="${x(0).toFixed(1)}" cy="${y(entry.values[0]).toFixed(1)}" r="5" fill="${entry.color}" stroke="#12100e" stroke-width="2"></circle>`);
    }
  } else if (episodes.length <= 6) {
    parts.push('<g aria-hidden="true">');
    for (const entry of visible) {
      for (let index = 0; index < entry.values.length; index++) {
        parts.push(`<circle cx="${x(index).toFixed(1)}" cy="${y(entry.values[index]).toFixed(1)}" r="2.4" fill="${entry.color}"></circle>`);
      }
    }
    parts.push('</g>');
  }

  parts.push(`
    <g class="hover-layer" aria-hidden="true" style="display:none">
      <line class="hover-line" y1="${margin.top}" y2="${baseline}"></line>
      <g class="hover-dots"></g>
    </g>
    <rect class="chart-hit" x="${margin.left}" y="${margin.top}" width="${plotW}" height="${plotH}" fill="transparent" pointer-events="all"></rect>
  `);
  parts.push('</svg>');
  parts.push('<div class="chart-tip" hidden aria-hidden="true"></div>');

  wrap.innerHTML = parts.join('');

  chartState.geo = {
    width,
    height,
    left: margin.left,
    top: margin.top,
    plotW,
    plotH,
    x,
    y,
    n: episodes.length,
    episodes,
    series: visible,
    mode: 'cumulative'
  };
  chartState.activeIndex = null;

  if (!visible.length) updateChartNote(state);
}

function drawBarChart(state, wrap, width, height, episodes, series) {
  const margin = { top: 16, right: 16, bottom: 30, left: width < 360 ? 32 : 42 };
  const plotW = Math.max(40, width - margin.left - margin.right);
  const plotH = Math.max(40, height - margin.top - margin.bottom);
  const domain = chartDomain(series);
  const { lo, hi } = domain;
  const y = (value) => margin.top + ((hi - value) / (hi - lo)) * plotH;
  const baseline = margin.top + plotH;
  const zeroY = y(0);
  const band = plotW / episodes.length;
  const groupWidth = band * 0.72;
  const barWidth = Math.max(1.5, groupWidth / Math.max(1, series.length));
  const center = (index) => margin.left + band * index + band / 2;
  const visible = series.filter((entry) => !chartState.hidden.has(entry.key));

  const parts = [];
  parts.push(`<svg viewBox="0 0 ${width} ${height}" width="100%" height="100%" role="presentation" focusable="false">`);

  for (const tick of domain.steps) {
    const yy = y(tick);
    const zero = tick === 0;
    parts.push(`<line class="grid-line${zero ? ' grid-line--zero' : ''}" x1="${margin.left}" x2="${margin.left + plotW}" y1="${yy.toFixed(1)}" y2="${yy.toFixed(1)}"></line>`);
    parts.push(`<text class="axis-text" x="${margin.left - 8}" y="${(yy + 3.5).toFixed(1)}" text-anchor="end">${esc(formatPoints(tick))}</text>`);
  }

  const maxLabels = Math.max(2, Math.floor(plotW / 50));
  const labelStep = Math.ceil(episodes.length / maxLabels);
  for (let index = 0; index < episodes.length; index += labelStep) {
    parts.push(`<text class="axis-text" x="${center(index).toFixed(1)}" y="${height - 10}" text-anchor="middle">E${esc(episodes[index].number)}</text>`);
  }

  for (let index = 0; index < episodes.length; index++) {
    const startX = margin.left + band * index + (band - groupWidth) / 2;
    visible.forEach((entry, position) => {
      const value = entry.values[index] || 0;
      if (value === 0) return;
      const top = value >= 0 ? y(value) : zeroY;
      const barHeight = Math.max(1, Math.abs(y(value) - zeroY));
      const xPos = startX + position * barWidth;
      parts.push(`<rect class="series-bar" data-key="${esc(entry.key)}" x="${xPos.toFixed(1)}" y="${top.toFixed(1)}" width="${Math.max(1, barWidth - 1.2).toFixed(1)}" height="${barHeight.toFixed(1)}" fill="${entry.color}" rx="1.5" opacity="0.9"></rect>`);
    });
  }

  parts.push(`
    <g class="hover-layer" aria-hidden="true" style="display:none">
      <line class="hover-line" y1="${margin.top}" y2="${baseline}"></line>
    </g>
    <rect class="chart-hit" x="${margin.left}" y="${margin.top}" width="${plotW}" height="${plotH}" fill="transparent" pointer-events="all"></rect>
  `);
  parts.push('</svg>');
  parts.push('<div class="chart-tip" hidden aria-hidden="true"></div>');

  wrap.innerHTML = parts.join('');

  chartState.geo = {
    width,
    height,
    left: margin.left,
    top: margin.top,
    plotW,
    plotH,
    x: center,
    y,
    n: episodes.length,
    episodes,
    series: visible,
    mode: 'distribution'
  };
  chartState.activeIndex = null;

  if (!visible.length) updateChartNote(state);
}

function scheduleChartDraw(state) {
  if (chartState.raf) cancelAnimationFrame(chartState.raf);
  chartState.raf = requestAnimationFrame(() => {
    chartState.raf = 0;
    drawChart(state);
  });
}

function syncChartState() {
  chartState.entity = pageState.chartEntity === 'people' ? 'people' : 'teams';
  chartState.mode = pageState.chartMode === 'distribution' ? 'distribution' : 'cumulative';
}

function rerenderChart(state) {
  const host = document.getElementById('chart-host');
  if (!host) return;
  host.innerHTML = renderChartSection(state);
  chartState.wrap = null;
  chartState.geo = null;
  chartState.activeIndex = null;
  if (initChart(state)) {
    requestAnimationFrame(() => {
      drawChart(state);
      updateDistributionSummary(state);
    });
  }
}

function bindChartControls(state) {
  document.querySelectorAll('[data-chart-entity]').forEach((button) => {
    button.addEventListener('click', () => {
      const entity = button.dataset.chartEntity;
      if (!['teams', 'people'].includes(entity) || pageState.chartEntity === entity) return;
      pageState.chartEntity = entity;
      chartState.hidden.clear();
      rerenderChart(state);
    });
  });

  document.querySelectorAll('[data-chart-mode]').forEach((button) => {
    button.addEventListener('click', () => {
      const mode = button.dataset.chartMode;
      if (!['cumulative', 'distribution'].includes(mode) || pageState.chartMode === mode) return;
      pageState.chartMode = mode;
      rerenderChart(state);
    });
  });
}

function initChart(state) {
  bindChartControls(state);
  const wrap = document.getElementById('chart-wrap');
  const legend = document.getElementById('chart-legend');
  if (!wrap || !legend) return false;

  chartState.wrap = wrap;
  chartState.geo = null;
  chartState.activeIndex = null;

  const { entities } = buildChartData(state, chartState.mode);
  const validKeys = new Set(entities.map((entity) => entity.key));
  for (const key of [...chartState.hidden]) {
    if (!validKeys.has(key)) chartState.hidden.delete(key);
  }

  legend.innerHTML = renderLegendItems(state);
  updateLegendPressed(state);

  legend.addEventListener('click', (event) => {
    const button = event.target.closest('.legend-item');
    if (button) {
      const key = button.dataset.key;
      if (chartState.hidden.has(key)) chartState.hidden.delete(key);
      else chartState.hidden.add(key);
      updateLegendPressed(state);
      updateChartNote(state);
      drawChart(state);
      updateDistributionSummary(state);
      return;
    }
    if (event.target.closest('#legend-reset')) {
      chartState.hidden.clear();
      updateLegendPressed(state);
      updateChartNote(state);
      drawChart(state);
      updateDistributionSummary(state);
      const first = legend.querySelector('.legend-item');
      if (first) first.focus();
    }
  });

  const setHighlight = (key) => {
    const active = key != null;
    wrap.classList.toggle('is-highlighting', active);
    wrap.querySelectorAll('[data-key]').forEach((node) => {
      node.classList.toggle('is-highlighted', active && node.dataset.key === key);
    });
  };

  const onLegendHover = (event) => {
    const item = event.target.closest('.legend-item');
    if (!item) return;
    if (event.type === 'pointerout' && item.contains(event.relatedTarget)) return;
    setHighlight(event.type === 'pointerover' ? item.dataset.key : null);
  };
  legend.addEventListener('pointerover', onLegendHover);
  legend.addEventListener('pointerout', onLegendHover);

  const onLegendFocus = (event) => {
    const item = event.target.closest('.legend-item');
    if (!item) return;
    if (event.type === 'focusout' && item.contains(event.relatedTarget)) return;
    setHighlight(event.type === 'focusin' ? item.dataset.key : null);
  };
  legend.addEventListener('focusin', onLegendFocus);
  legend.addEventListener('focusout', onLegendFocus);

  wrap.addEventListener('pointermove', (event) => {
    if (event.pointerType === 'touch' && !chartState.touchPinned) return;
    const index = indexFromPointer(event);
    if (index != null) showChartTip(index, state);
  });

  wrap.addEventListener('pointerdown', (event) => {
    chartState.touchPinned = event.pointerType !== 'mouse';
    const index = indexFromPointer(event);
    if (index != null) showChartTip(index, state);
  });

  wrap.addEventListener('pointerleave', (event) => {
    if (event.pointerType !== 'touch') hideChartTip();
  });

  wrap.addEventListener('keydown', (event) => {
    const geo = chartState.geo;
    if (!geo) return;
    let index = chartState.activeIndex;

    if (event.key === 'ArrowRight' || event.key === 'ArrowLeft' || event.key === 'Home' || event.key === 'End') {
      event.preventDefault();
      if (event.key === 'Home') index = 0;
      else if (event.key === 'End') index = geo.n - 1;
      else if (index == null) index = event.key === 'ArrowRight' ? 0 : geo.n - 1;
      else index = Math.min(geo.n - 1, Math.max(0, index + (event.key === 'ArrowRight' ? 1 : -1)));
      showChartTip(index, state);
    } else if (event.key === 'Escape') {
      hideChartTip();
    }
  });

  if (!chartState.observeBound) {
    document.addEventListener('pointerdown', (event) => {
      if (chartState.wrap && !chartState.wrap.contains(event.target)) hideChartTip();
    });
    chartState.observeBound = true;
  }

  if (chartState.ro) chartState.ro.disconnect();
  chartState.ro = new ResizeObserver(() => scheduleChartDraw(state));
  chartState.ro.observe(wrap);

  updateChartNote(state);
  updateDistributionSummary(state);
  updateChartShellTexts();
  return true;
}

function updateChartShellTexts() {
  const wrap = chartState.wrap || document.getElementById('chart-wrap');
  const help = document.getElementById('chart-help');
  if (wrap) {
    wrap.setAttribute('aria-label', chartState.mode === 'distribution'
      ? 'Points earned in each episode'
      : 'Cumulative points by episode');
  }
  if (help) {
    help.textContent = chartState.mode === 'distribution'
      ? 'Hover or tap an episode to read each total and its share of the episode’s points. Select a name in the legend to hide or show its bars.'
      : 'Hover or tap the chart — or focus it and use ← and → — to read every total. Select a name in the legend to hide or show its line.';
  }
}

function updateLegendPressed(state) {
  const legend = document.getElementById('chart-legend');
  if (!legend) return;

  legend.querySelectorAll('.legend-item').forEach((button) => {
    button.setAttribute('aria-pressed', chartState.hidden.has(button.dataset.key) ? 'false' : 'true');
  });

  const reset = document.getElementById('legend-reset');
  if (reset) reset.hidden = chartState.hidden.size === 0;

  const note = document.getElementById('chart-note');
  if (note && chartState.hidden.size >= chartEntityList(state).length && chartEntityList(state).length > 0) {
    note.textContent = 'Everything is hidden. Choose a name in the legend to bring it back.';
    note.hidden = false;
  }
}

function updateChartNote(state) {
  const note = document.getElementById('chart-note');
  if (!note) return;

  const total = chartEntityList(state).length;
  if (!total) {
    note.hidden = true;
    return;
  }

  if (chartState.hidden.size >= total) {
    note.textContent = 'Everything is hidden. Choose a name in the legend to bring it back.';
    note.hidden = false;
    return;
  }

  if (!state.scores.length) {
    note.textContent = 'No points have been awarded yet. The chart is ready when you are.';
    note.hidden = false;
    return;
  }

  note.hidden = true;
}

function indexFromPointer(event) {
  const geo = chartState.geo;
  const wrap = chartState.wrap;
  if (!geo || !wrap) return null;

  const rect = wrap.getBoundingClientRect();
  if (!rect.width) return null;
  const scale = geo.width / rect.width;
  const px = (event.clientX - rect.left) * scale;

  if (geo.n === 1) return 0;
  const ratio = (px - geo.left) / geo.plotW;
  return Math.min(geo.n - 1, Math.max(0, Math.round(ratio * (geo.n - 1))));
}

function showChartTip(index, state) {
  const geo = chartState.geo;
  const wrap = chartState.wrap;
  if (!geo || !wrap) return;

  const series = geo.series;
  if (!series.length) {
    hideChartTip();
    return;
  }

  const episode = geo.episodes[index];
  if (!episode) return;

  chartState.activeIndex = index;
  const xPos = geo.x(index);

  const hoverLayer = wrap.querySelector('.hover-layer');
  const hoverLine = wrap.querySelector('.hover-line');
  const hoverDots = wrap.querySelector('.hover-dots');
  if (hoverLayer && hoverLine) {
    hoverLayer.style.display = '';
    hoverLine.setAttribute('x1', xPos.toFixed(1));
    hoverLine.setAttribute('x2', xPos.toFixed(1));
    if (hoverDots) {
      hoverDots.innerHTML = geo.mode === 'distribution'
        ? ''
        : series.map((entry) => (
            `<circle cx="${xPos.toFixed(1)}" cy="${geo.y(entry.values[index]).toFixed(1)}" r="3.4" fill="${entry.color}" stroke="#12100e" stroke-width="1.5"></circle>`
          )).join('');
    }
  }

  const tip = wrap.querySelector('.chart-tip');
  if (!tip) return;

  const rows = series.map((entry) => ({
    name: entry.name || 'Unnamed',
    value: entry.values[index],
    color: entry.color
  })).sort((a, b) => b.value - a.value || a.name.localeCompare(b.name));

  const total = rows.reduce((sum, row) => sum + row.value, 0);
  const dense = rows.length > 6;
  const subtitle = geo.mode === 'distribution'
    ? ` · ${formatPoints(total)} pts shared`
    : '';

  tip.innerHTML = `
    <div class="chart-tip__title">E${esc(episode.number)}${episode.name ? ` — ${esc(episode.name)}` : ''}${esc(subtitle)}</div>
    <div class="chart-tip__list${dense ? ' chart-tip__list--dense' : ''}">
      ${rows.map((row) => `
        <div class="chart-tip__row">
          <span class="chart-tip__name">
            <span class="legend-swatch" style="background:${row.color}" aria-hidden="true"></span>
            <span>${esc(row.name)}</span>
          </span>
          <span class="chart-tip__val${row.value < 0 ? ' is-neg' : ''}">${formatPoints(row.value)}${geo.mode === 'distribution' ? `<small> ${formatShare(row.value, total)}</small>` : ''}</span>
        </div>
      `).join('')}
    </div>
  `;

  tip.hidden = false;
  const usableWidth = wrap.clientWidth;
  const half = tip.offsetWidth / 2 + 6;
  const cssX = xPos * (usableWidth / geo.width);
  tip.style.left = `${Math.min(Math.max(cssX, half), usableWidth - half)}px`;
}

function hideChartTip() {
  const wrap = chartState.wrap;
  chartState.activeIndex = null;
  chartState.touchPinned = false;
  if (!wrap) return;

  const tip = wrap.querySelector('.chart-tip');
  if (tip) tip.hidden = true;
  const hoverLayer = wrap.querySelector('.hover-layer');
  if (hoverLayer) hoverLayer.style.display = 'none';
}

/* ---------- chart: distribution summary ---------- */

function updateDistributionSummary(state) {
  const host = document.getElementById('distribution-summary');
  if (!host) return;

  const rows = [...chartDistributionSource(state)].sort((a, b) => num(a.episodeNumber) - num(b.episodeNumber));
  const cumulative = [...chartSeriesSource(state)].sort((a, b) => num(a.episodeNumber) - num(b.episodeNumber));
  const entities = chartEntityList(state).filter((entity) => !chartState.hidden.has(entity.key));

  if (!rows.length || !chartEntityList(state).length) {
    host.innerHTML = '';
    return;
  }

  const list = rows.map((row) => {
    const values = entities.map((entity) => ({ entity, value: num(row.points[String(entity.id)]) }));
    const total = values.reduce((sum, item) => sum + item.value, 0);
    const sorted = [...values].sort((a, b) => b.value - a.value || a.entity.name.localeCompare(b.entity.name));
    const leader = sorted[0] || null;
    const min = values.length ? Math.min(...values.map((item) => item.value)) : 0;
    const max = values.length ? Math.max(...values.map((item) => item.value)) : 0;
    return { row, total, leader, min, max };
  });

  const leaders = [];
  for (const row of cumulative) {
    const values = entities.map((entity) => ({ entity, value: num(row.points[String(entity.id)]) }))
      .sort((a, b) => b.value - a.value || a.entity.name.localeCompare(b.entity.name));
    if (values.length) leaders.push({ number: row.episodeNumber, key: values[0].entity.key });
  }
  const changes = leaders.filter((entry, index) => index > 0 && entry.key !== leaders[index - 1].key);
  const progression = changes.length
    ? `Lead changes at ${changes.map((entry) => `E${esc(entry.number)}`).join(', ')}.`
    : 'Wire-to-wire: one name has led from the first episode.';

  const entityLabel = chartState.entity === 'people' ? 'contestant' : 'team';
  const rowsHtml = list.map(({ row, total, leader, min, max }) => `
    <li class="dist-row">
      <span class="dist-row__ep">E${esc(row.episodeNumber)}</span>
      <span class="dist-row__leader">
        ${leader ? `<span>${esc(leader.entity.name)}</span><b>${formatPoints(leader.value)}</b>` : '<span>—</span>'}
      </span>
      <span class="dist-row__share" title="Leader’s share of the episode total">${formatShare(leader ? leader.value : 0, total)}</span>
      <span class="dist-row__range" title="Lowest to highest ${esc(entityLabel)} score · episode total">${formatPoints(min)}–${formatPoints(max)} · ${formatPoints(total)} total</span>
    </li>
  `).join('');

  host.innerHTML = `
    <div class="dist-summary">
      <div class="dist-summary__head">
        <span>Point distribution · per episode</span>
        <span class="dist-summary__progression">${progression}</span>
      </div>
      <ul class="dist-list">${rowsHtml}</ul>
    </div>
  `;
}

/* ---------- render: episode breakdown ---------- */

function ensureSelectedEpisode(state) {
  const episodes = sortedEpisodes(state);
  if (!episodes.length) {
    pageState.selectedEpisodeId = null;
    return;
  }
  const exists = episodes.some((episode) => episode.id === pageState.selectedEpisodeId);
  if (!exists) {
    const withScores = episodes.filter((episode) =>
      state.scores.some((score) => score.episodeId === episode.id)
    );
    const latestScored = withScores.length ? withScores[withScores.length - 1] : null;
    pageState.selectedEpisodeId = (latestScored || episodes[episodes.length - 1]).id;
  }
}

function renderBreakdownSection(state) {
  const episodes = sortedEpisodes(state);
  const buttons = [
    { group: 'breakdown-view', value: 'episode', label: 'Episode scorecard', active: pageState.breakdownView === 'episode' },
    { group: 'breakdown-view', value: 'history', label: 'All Episodes History', active: pageState.breakdownView === 'history' }
  ];

  if (!episodes.length) {
    return `
      <section class="section section--episodes" aria-labelledby="breakdown-title">
        <div class="section-head">
          <div>
            <p class="eyebrow">03 · Episode by episode</p>
            <h2 id="breakdown-title">Episode history</h2>
          </div>
        </div>
        <div class="panel empty-inline">
          <strong>No episodes yet.</strong> Create one in the <a href="/admin">admin console</a> to see the per-task scores here.
        </div>
      </section>
    `;
  }

  const body = pageState.breakdownView === 'history'
    ? renderHistory(state)
    : renderEpisodeScorecard(state, episodes);

  return `
    <section class="section section--episodes" aria-labelledby="breakdown-title">
      <div class="section-head section-head--stacked">
        <div>
          <p class="eyebrow">03 · Episode by episode</p>
          <h2 id="breakdown-title">Episode history</h2>
        </div>
        <div class="chart-controls">
          ${segmentedControl('Breakdown view', buttons)}
        </div>
      </div>
      <div class="panel" id="episode-panel">${body}</div>
    </section>
  `;
}

function renderEpisodeScorecard(state, episodes) {
  const selected = pageState.selectedEpisodeId;
  const options = episodes.map((episode) => (
    `<option value="${episode.id}"${episode.id === selected ? ' selected' : ''}>E${esc(episode.number)}${episode.name ? ` — ${esc(episode.name)}` : ''}</option>`
  )).join('');

  return `
    <div class="episode-bar">
      <div class="field">
        <label for="episode-select">Episode</label>
        <select id="episode-select">${options}</select>
      </div>
      <div class="episode-nav">
        <button type="button" class="icon-btn" id="ep-prev" aria-label="Previous episode">←</button>
        <button type="button" class="icon-btn" id="ep-next" aria-label="Next episode">→</button>
      </div>
      <p class="episode-meta" id="episode-meta"></p>
      <a class="btn btn--ghost btn--sm recap-open" id="episode-recap-link" href="/?recap=${selected}">
        Recap <span aria-hidden="true">→</span>
      </a>
      <a class="btn btn--ghost btn--sm recap-open" href="/?recap=season">Season recap</a>
    </div>
    <div id="episode-body"></div>
  `;
}

function bindBreakdown() {
  document.querySelectorAll('[data-breakdown-view]').forEach((button) => {
    button.addEventListener('click', () => {
      const view = button.dataset.breakdownView;
      if (!['episode', 'history'].includes(view) || pageState.breakdownView === view) return;
      pageState.breakdownView = view;
      const host = document.getElementById('breakdown-host');
      if (!host) return;
      host.innerHTML = renderBreakdownSection(pageState.data);
      bindBreakdown();
      renderBreakdown(pageState.data);
    });
  });

  const select = document.getElementById('episode-select');
  if (!select) return;

  select.addEventListener('change', () => {
    selectEpisode(Number(select.value), { push: true });
  });

  const previous = document.getElementById('ep-prev');
  const next = document.getElementById('ep-next');
  const step = (delta) => {
    const episodes = sortedEpisodes(pageState.data);
    const index = episodes.findIndex((episode) => episode.id === pageState.selectedEpisodeId);
    const target = episodes[index + delta];
    if (target) selectEpisode(target.id, { push: true });
  };

  if (previous) previous.addEventListener('click', () => step(-1));
  if (next) next.addEventListener('click', () => step(1));
}

function renderBreakdown(state) {
  if (pageState.breakdownView !== 'episode') return;

  const body = document.getElementById('episode-body');
  if (!body) return;

  const episodes = sortedEpisodes(state);
  if (!episodes.length) {
    body.innerHTML = '';
    return;
  }

  let episode = episodes.find((entry) => entry.id === pageState.selectedEpisodeId);
  if (!episode) episode = episodes[episodes.length - 1];
  pageState.selectedEpisodeId = episode.id;

  const select = document.getElementById('episode-select');
  if (select) select.value = String(episode.id);

  const recapLink = document.getElementById('episode-recap-link');
  if (recapLink) recapLink.href = `/?recap=${episode.id}`;

  const index = episodes.findIndex((entry) => entry.id === episode.id);
  const previous = document.getElementById('ep-prev');
  const next = document.getElementById('ep-next');
  if (previous) previous.disabled = index <= 0;
  if (next) next.disabled = index >= episodes.length - 1;

  const scores = state.scores.filter((score) => score.episodeId === episode.id);
  const meta = document.getElementById('episode-meta');
  if (meta) {
    const dateText = formatDate(episode.playedOn) || 'date not recorded';
    meta.textContent = `${dateText} · ${episode.tasks.length} ${episode.tasks.length === 1 ? 'task' : 'tasks'} · ${scores.length} ${scores.length === 1 ? 'score' : 'scores'}`;
  }

  if (!scores.length) {
    body.innerHTML = `
      <div class="empty-inline">
        <strong>No scores for this episode yet.</strong>
        <a href="/admin">Upload the scores in the admin console</a>.
      </div>
    `;
    return;
  }

  body.innerHTML = `
    ${renderEpisodeTeams(state, episode)}
    ${renderScoreTable(state, episode, scores)}
  `;
}

function renderEpisodeTeams(state, episode) {
  if (!state.teams.length) return '';

  const distribution = state.teamEpisodeDistribution.find((row) => row.episodeId === episode.id);

  const cards = state.teams.map((team) => {
    const members = membersOf(state, team);
    const points = distribution ? num(distribution.points[String(team.id)]) : 0;
    return `
      <article class="episode-team">
        ${avatarMarkup(team.name, team.photoUrl, { team: true, color: teamColor(state, team.id) })}
        <div class="episode-team__body">
          <div class="episode-team__head">
            <span class="episode-team__name">${esc(team.name || 'Unnamed team')}</span>
            <span class="episode-team__points">${formatPoints(points)}<small> pts</small></span>
          </div>
          <p class="episode-team__members">${esc(members.length ? members.map((person) => person.name).join(' · ') : 'No members assigned')}</p>
        </div>
      </article>
    `;
  }).join('');

  return `
    <div class="episode-teams" aria-label="Teams in this episode">
      <p class="episode-teams__title">Teams this episode</p>
      <div class="episode-teams__grid">${cards}</div>
    </div>
  `;
}

function renderScoreTable(state, episode, scores) {
  const personById = new Map(state.people.map((person) => [person.id, person]));
  const teamById = new Map(state.teams.map((team) => [team.id, team]));

  const columns = episode.tasks.map((task, index) => ({
    key: String(task.id),
    label: String(index + 1),
    title: task.title || `Task ${index + 1}`,
    kind: 'task'
  }));

  const knownTaskIds = new Set(episode.tasks.map((task) => task.id));
  const general = scores.filter((score) => score.taskId == null);
  if (general.length) {
    columns.push({ key: '__general', label: 'G', title: 'Scores not tied to a task', kind: 'general' });
  }
  const orphans = scores.some((score) => score.taskId != null && !knownTaskIds.has(score.taskId));
  if (orphans) {
    columns.push({ key: '__other', label: '—', title: 'Scores attached to a task that no longer exists', kind: 'other' });
  }

  const rows = new Map();
  const rowKey = (type, id) => `${type}:${id}`;

  for (const score of scores) {
    let type;
    let id;
    let name;
    let color = null;
    let photoUrl = '';
    let teamName = '';

    if (score.personId != null) {
      type = 'person';
      id = score.personId;
      const person = personById.get(id);
      name = person && person.name ? person.name : 'Unknown contestant';
      photoUrl = person ? person.photoUrl : '';
      color = personColor(state, id);
      const team = teamForPerson(state, id);
      teamName = team ? team.name : '';
    } else if (score.teamId != null) {
      type = 'team';
      id = score.teamId;
      const team = teamById.get(id);
      name = team && team.name ? team.name : 'Unknown team';
      photoUrl = team ? team.photoUrl : '';
      color = teamColor(state, id);
    } else {
      continue;
    }

    const key = rowKey(type, id);
    let row = rows.get(key);
    if (!row) {
      row = { key, type, id, name, color, photoUrl, teamName, cells: new Map(), total: 0 };
      rows.set(key, row);
    }

    let columnKey;
    if (score.taskId == null) columnKey = '__general';
    else if (knownTaskIds.has(score.taskId)) columnKey = String(score.taskId);
    else columnKey = '__other';

    row.cells.set(columnKey, (row.cells.get(columnKey) || 0) + score.points);
    row.total += score.points;
  }

  const byTotal = (a, b) => b.total - a.total || a.name.localeCompare(b.name);
  const allRows = [...rows.values()];
  const peopleRows = allRows.filter((row) => row.type === 'person').sort(byTotal);
  const teamRows = allRows.filter((row) => row.type === 'team').sort(byTotal);

  const headCells = columns.map((column) => {
    const accessible = column.kind === 'task'
      ? `Task ${column.label}: ${column.title}`
      : column.title;
    return `<th scope="col" class="task-col" title="${esc(column.title)}">
      <span class="task-tag" aria-hidden="true">${esc(column.label)}</span>
      <span class="sr-only">${esc(accessible)}</span>
    </th>`;
  }).join('');

  const renderRow = (row) => {
    const cells = columns.map((column) => {
      const value = row.cells.get(column.key);
      if (value == null) return '<td class="score-cell is-missing" aria-label="No score">–</td>';
      return `<td class="score-cell${value < 0 ? ' is-neg' : ''}">${formatPoints(value)}</td>`;
    }).join('');

    const members = row.type === 'team' ? membersOf(state, teamById.get(row.id)) : [];
    const subline = row.type === 'team'
      ? (members.length ? members.map((person) => person.name).join(' · ') : 'No members assigned')
      : (row.teamName ? row.teamName : 'No team');

    return `<tr>
      <th scope="row">
        <span class="subject-cell">
          ${avatarMarkup(row.name, row.photoUrl, { team: row.type === 'team', color: row.color })}
          <span class="subject-cell__text">
            <span class="subject-cell__name" title="${esc(row.name)}">${esc(row.name)}</span>
            <span class="subject-cell__sub">${esc(subline)}</span>
          </span>
          ${row.type === 'team' ? '<span class="tag-team">Team</span>' : (row.teamName ? `<span class="tag-team tag-team--quiet">${esc(row.teamName)}</span>` : '')}
        </span>
      </th>
      ${cells}
      <td class="row-total${row.total < 0 ? ' is-neg' : ''}">${formatPoints(row.total)}</td>
    </tr>`;
  };

  const teamHtml = teamRows.map(renderRow).join('');
  const peopleHtml = peopleRows.map(renderRow).join('');
  const teamGroup = teamRows.length
    ? `<tr class="team-group"><th scope="colgroup" colspan="${columns.length + 2}">Teams</th></tr>${teamHtml}`
    : '';
  const peopleGroup = peopleRows.length
    ? `<tr class="team-group"><th scope="colgroup" colspan="${columns.length + 2}">Contestants</th></tr>${peopleHtml}`
    : '';

  const keyItems = columns.map((column) => (
    `<li><b>${esc(column.label)}</b>${esc(column.title)}</li>`
  )).join('');

  return `
    <div class="table-scroll" tabindex="0" role="region" aria-label="Scores for episode ${esc(episode.number)}">
      <table class="score-table">
        <caption class="sr-only">Per-task scores for episode ${esc(episode.number)}${episode.name ? `: ${esc(episode.name)}` : ''}</caption>
        <thead>
          <tr>
            <th scope="col">Team / contestant</th>
            ${headCells}
            <th scope="col">Total</th>
          </tr>
        </thead>
        <tbody>
          ${teamGroup}
          ${peopleGroup}
        </tbody>
      </table>
    </div>
    <p class="table-hint">Swipe the table sideways to see every task.</p>
    <ul class="task-key" aria-label="Task key">${keyItems}</ul>
  `;
}

/* ---------- render: all episodes history ---------- */

function distributionValue(rows, episodeId, id) {
  const row = rows.find((entry) => entry.episodeId === episodeId);
  return row ? num(row.points[String(id)]) : 0;
}

function renderHistory(state) {
  const episodes = sortedEpisodes(state);
  const teamRows = state.leaderboard.teams;
  const personPoints = new Map(state.leaderboard.individuals.map((entry) => [entry.personId, entry.points]));
  const unassigned = state.leaderboard.individuals.filter((entry) => !teamForPerson(state, entry.personId));

  if (!state.scores.length) {
    return '<div class="empty-inline"><strong>No points recorded yet.</strong> The history ledger fills as scores are uploaded.</div>';
  }

  const headerCells = episodes.map((episode) => (
    `<th scope="col" class="history-ep-col" title="${esc(episode.name || '')}">E${esc(episode.number)}</th>`
  )).join('');

  const teamBlocks = teamRows.map((entry) => {
    const team = state.teams.find((item) => item.id === entry.teamId) || { id: entry.teamId, name: entry.name, memberIds: entry.memberIds || [], photoUrl: '' };
    const members = membersOf(state, team);
    const teamCells = episodes.map((episode) => {
      const value = distributionValue(state.teamEpisodeDistribution, episode.id, entry.teamId);
      return `<td class="score-cell${value < 0 ? ' is-neg' : ''}">${formatPoints(value)}</td>`;
    }).join('');

    const teamRow = `<tr class="history-team-row">
      <th scope="row">
        <span class="subject-cell">
          ${avatarMarkup(team.name, team.photoUrl, { team: true, color: teamColor(state, entry.teamId) })}
          <span class="subject-cell__text">
            <span class="subject-cell__name">${esc(entry.name || 'Unnamed team')}</span>
            <span class="subject-cell__sub">${formatPoints(entry.points)} team · ${formatPoints(entry.memberPoints)} players</span>
          </span>
        </span>
      </th>
      ${teamCells}
      <td class="row-total">${formatPoints(entry.totalPoints)}</td>
    </tr>`;

    const memberRows = members.map((person) => {
      const cells = episodes.map((episode) => {
        const value = distributionValue(state.episodeDistribution, episode.id, person.id);
        return `<td class="score-cell${value < 0 ? ' is-neg' : ''}">${formatPoints(value)}</td>`;
      }).join('');
      return `<tr class="history-member-row">
        <th scope="row">
          <span class="subject-cell subject-cell--indent">
            ${avatarMarkup(person.name, person.photoUrl, { color: personColor(state, person.id) })}
            <span class="subject-cell__text">
              <span class="subject-cell__name">${esc(person.name || 'Unnamed contestant')}</span>
              <span class="subject-cell__sub">Player · ${esc(team.name || '')}</span>
            </span>
          </span>
        </th>
        ${cells}
        <td class="row-total">${formatPoints(personPoints.get(person.id) || 0)}</td>
      </tr>`;
    }).join('');

    return `${teamRow}${memberRows}`;
  }).join('');

  const unassignedRows = unassigned.length
    ? `<tr class="team-group"><th scope="colgroup" colspan="${episodes.length + 2}">Not in a team</th></tr>` +
      unassigned.map((entry) => {
        const person = state.people.find((item) => item.id === entry.personId);
        const cells = episodes.map((episode) => {
          const value = distributionValue(state.episodeDistribution, episode.id, entry.personId);
          return `<td class="score-cell${value < 0 ? ' is-neg' : ''}">${formatPoints(value)}</td>`;
        }).join('');
        return `<tr class="history-member-row">
          <th scope="row">
            <span class="subject-cell">
              ${avatarMarkup(entry.name, person ? person.photoUrl : '', { color: personColor(state, entry.personId) })}
              <span class="subject-cell__text">
                <span class="subject-cell__name">${esc(entry.name || 'Unnamed contestant')}</span>
                <span class="subject-cell__sub">No team</span>
              </span>
            </span>
          </th>
          ${cells}
          <td class="row-total">${formatPoints(entry.points)}</td>
        </tr>`;
      }).join('')
    : '';

  const historyEpisodes = episodes.map((episode) => {
    const scores = state.scores.filter((score) => score.episodeId === episode.id);
    if (!scores.length) return '';
    const date = formatDate(episode.playedOn);
    const total = scores.reduce((sum, score) => sum + score.points, 0);
    return `
      <details class="history-ep">
        <summary>
          <span class="badge">E${esc(episode.number)}</span>
          <span class="history-ep__name">${esc(episode.name || 'Untitled episode')}</span>
          <span class="history-ep__meta">${date ? `${esc(date)} · ` : ''}${episode.tasks.length} ${episode.tasks.length === 1 ? 'task' : 'tasks'} · ${formatPoints(total)} pts</span>
        </summary>
        <div class="history-ep__body">${renderScoreTable(state, episode, scores)}</div>
      </details>
    `;
  }).join('');

  return `
    <div class="history">
      <div class="history-head">
        <div>
          <p class="eyebrow">Ledger</p>
          <h3>Every episode, every point</h3>
        </div>
        <p class="history-note">Teams with their players, episode by episode. Totals run left to right.</p>
      </div>
      <div class="table-scroll history-scroll" tabindex="0" role="region" aria-label="Points by episode for every team and player">
        <table class="history-table">
          <caption class="sr-only">Points by episode for every team and player</caption>
          <thead>
            <tr>
              <th scope="col">Team / player</th>
              ${headerCells}
              <th scope="col">Total</th>
            </tr>
          </thead>
          <tbody>
            ${teamBlocks}
            ${unassignedRows}
          </tbody>
        </table>
      </div>
      <p class="table-hint">Swipe the ledger sideways to reach later episodes.</p>
      <div class="history-episodes">
        <p class="history-episodes__title">Task-by-task history</p>
        ${historyEpisodes || '<p class="empty-inline">No scored episodes yet.</p>'}
      </div>
    </div>
  `;
}

/* ---------- loading ---------- */

async function fetchState() {
  const response = await fetch('/api/state', {
    headers: { Accept: 'application/json' },
    credentials: 'same-origin',
    cache: 'no-store'
  });

  let payload = null;
  try {
    payload = await response.json();
  } catch (error) {
    payload = null;
  }

  if (!response.ok) {
    const message = payload && payload.error
      ? payload.error
      : `The server answered with ${response.status}.`;
    throw new Error(message);
  }

  return normalizeState(payload);
}

async function loadState() {
  const dashboard = document.getElementById('dashboard');
  if (!dashboard) return;

  try {
    pageState.data = await fetchState();
    if (pageState.mode === 'board') applyEpisodeFromLocation();
    if (pageState.mode === 'live') {
      startLive(pageState.data);
      setLiveStatus(true);
    } else if (pageState.mode === 'recap') {
      renderRecap(pageState.data);
    } else {
      render();
    }
  } catch (error) {
    const message = error instanceof TypeError
      ? 'Could not reach the server. Check your connection and try again.'
      : (error && error.message ? error.message : 'The scoreboard could not be loaded.');

    if (pageState.mode === 'live') {
      showLiveError(message);
      return;
    }

    if (pageState.mode === 'recap') {
      const kind = new URLSearchParams(window.location.search).get('recap') === 'season'
        ? 'season'
        : 'episode';
      dashboard.innerHTML = recapMissing(message, kind);
      return;
    }

    dashboard.innerHTML = `
      <div class="panel empty-state error-panel">
        <h2>The scoreboard is missing</h2>
        <p>${esc(message)}</p>
        <div class="cta-row">
          <button type="button" class="btn" id="retry-load">Try again</button>
        </div>
      </div>
    `;
    const retry = document.getElementById('retry-load');
    if (retry) {
      retry.addEventListener('click', () => {
        dashboard.innerHTML = '<div class="boot"><span class="spinner" aria-hidden="true"></span><span>Reading the scoreboard…</span></div>';
        loadState();
      });
    }
  }
}

/* ---------- player profiles ---------- */

const overlayState = {
  personId: null,
  pushed: false,
  lastFocus: null
};

function profileDialog() {
  let dialog = document.getElementById('profile-dialog');
  if (dialog) return dialog;

  dialog = document.createElement('dialog');
  dialog.id = 'profile-dialog';
  dialog.className = 'profile-dialog';
  dialog.setAttribute('aria-labelledby', 'profile-name');
  document.body.appendChild(dialog);

  dialog.addEventListener('click', (event) => {
    if (event.target.closest('.profile-close') || event.target === dialog) {
      dialog.close();
    }
  });

  dialog.addEventListener('close', () => {
    const url = new URL(window.location.href);
    const wasOpen = overlayState.personId != null;
    overlayState.personId = null;
    document.documentElement.classList.remove('is-modal');

    if (overlayState.lastFocus && document.contains(overlayState.lastFocus)) {
      overlayState.lastFocus.focus({ preventScroll: true });
    }
    overlayState.lastFocus = null;

    if (!wasOpen || !url.searchParams.has('player')) return;
    if (overlayState.pushed) {
      overlayState.pushed = false;
      window.history.back();
    } else {
      url.searchParams.delete('player');
      window.history.replaceState(window.history.state, '', url);
    }
  });

  return dialog;
}

function onHistoryPop() {
  if (pageState.mode !== 'board') return;
  const player = new URLSearchParams(window.location.search).get('player');
  const dialog = document.getElementById('profile-dialog');

  if (player) {
    overlayState.pushed = true;
    openProfile(num(player), { push: false, focus: false });
    syncEpisodeFromLocation();
    return;
  }

  if (dialog && dialog.open) {
    overlayState.pushed = false;
    dialog.close();
  }

  syncEpisodeFromLocation();
}

function openProfile(personId, options = {}) {
  const state = pageState.data;
  if (!state || !personId) return;

  const entry = state.leaderboard.individuals.find((item) => item.personId === personId);
  if (!entry) return;

  const dialog = profileDialog();
  const shouldFocus = options.focus !== false;

  if (options.push && !overlayState.personId) {
    const url = new URL(window.location.href);
    url.searchParams.set('player', String(personId));
    window.history.pushState({ player: personId }, '', url);
    overlayState.pushed = true;
  }

  if (shouldFocus && !overlayState.personId) overlayState.lastFocus = document.activeElement;
  overlayState.personId = personId;

  dialog.innerHTML = profileMarkup(state, entry);

  if (!dialog.open) {
    document.documentElement.classList.add('is-modal');
    dialog.showModal();
  }

  if (shouldFocus) {
    const close = dialog.querySelector('.profile-close');
    if (close) close.focus({ preventScroll: true });
  }
}

function bindDashboardDelegates() {
  const dashboard = document.getElementById('dashboard');
  if (!dashboard || dashboard.dataset.delegates === '1') return;
  dashboard.dataset.delegates = '1';

  dashboard.addEventListener('click', (event) => {
    const trigger = event.target.closest('[data-profile-person]');
    if (!trigger) return;
    event.preventDefault();
    openProfile(num(trigger.dataset.profilePerson), { push: true });
  });
}

function profileHistory(state, personId) {
  const rows = [...state.episodeDistribution]
    .sort((a, b) => num(a.episodeNumber) - num(b.episodeNumber) || num(a.episodeId) - num(b.episodeId))
    .filter((row) => state.scores.some((score) => score.episodeId === row.episodeId))
    .map((row) => ({
      number: num(row.episodeNumber),
      points: num(row.points[String(personId)])
    }));

  let total = 0;
  return rows.map((row) => {
    total += row.points;
    return { ...row, total };
  });
}

function sparkline(rows) {
  if (rows.length === 0) {
    return '<p class="hint">No scored episodes yet — the line starts with the first score.</p>';
  }

  const width = 340;
  const height = 96;
  const pad = 10;
  const values = rows.map((row) => row.total);
  const max = Math.max(0, ...values);
  const min = Math.min(0, ...values);
  const span = Math.max(1, max - min);
  const x = (index) => rows.length === 1
    ? width / 2
    : pad + (index / (rows.length - 1)) * (width - pad * 2);
  const y = (value) => pad + ((max - value) / span) * (height - pad * 2);
  const baseline = height - pad;

  const points = rows.map((row, index) => `${x(index).toFixed(1)},${y(row.total).toFixed(1)}`);
  const area = `M${x(0).toFixed(1)},${baseline} L${points.join(' L')} L${x(rows.length - 1).toFixed(1)},${baseline} Z`;
  const dots = rows.map((row, index) => (
    `<circle class="${index === rows.length - 1 ? 'spark__dot spark__dot--last' : 'spark__dot'}" ` +
    `cx="${x(index).toFixed(1)}" cy="${y(row.total).toFixed(1)}" r="${index === rows.length - 1 ? 4 : 2.2}"></circle>`
  )).join('');
  const summary = rows
    .map((row) => `episode ${row.number}: ${formatPoints(row.points)} points, ${formatPoints(row.total)} total`)
    .join('; ');
  const last = rows[rows.length - 1];

  return `
    <figure class="spark">
      <svg viewBox="0 0 ${width} ${height}" role="img"
           aria-label="Cumulative points, episode by episode. ${esc(summary)}" focusable="false">
        <path class="spark__area" d="${area}"></path>
        <polyline class="spark__line" points="${points.join(' ')}"></polyline>
        ${dots}
      </svg>
      <figcaption class="spark__caption">
        <span>E${esc(rows[0].number)}</span>
        <span>cumulative</span>
        <span>${formatPoints(last.total)} pts · E${esc(last.number)}</span>
      </figcaption>
    </figure>
  `;
}

/* Best and worst task for one player, counting both their own scores and the
   scores of any team they belong to. */
function personTaskPicks(state, personId) {
  const teamIds = new Set(
    state.teams.filter((team) => team.memberIds.includes(personId)).map((team) => team.id)
  );
  const buckets = new Map();

  for (const score of state.scores) {
    const mine = score.personId === personId ||
      (score.teamId != null && teamIds.has(score.teamId));
    if (!mine) continue;

    const episode = state.episodes.find((item) => item.id === score.episodeId);
    const key = score.taskId == null ? `general:${score.episodeId}` : `task:${score.taskId}`;
    let bucket = buckets.get(key);
    if (!bucket) {
      const task = score.taskId != null && episode
        ? episode.tasks.find((item) => item.id === score.taskId)
        : null;
      bucket = {
        title: score.taskId == null
          ? `Episode ${episode ? episode.number : ''} scores`.trim()
          : (task && task.title ? task.title : 'Removed task'),
        episodeNumber: episode ? num(episode.number) : null,
        points: 0
      };
      buckets.set(key, bucket);
    }
    bucket.points += score.points;
  }

  const list = [...buckets.values()];
  if (!list.length) return { best: null, worst: null, single: false };

  const sorted = [...list].sort((a, b) => b.points - a.points || a.title.localeCompare(b.title));
  return {
    best: sorted[0],
    worst: sorted[sorted.length - 1],
    single: sorted.length < 2
  };
}

function pickCard(label, pick) {
  if (!pick) {
    return `<div class="pick pick--empty">
      <span class="pick__label">${esc(label)} task</span>
      <p>No tasks scored yet.</p>
    </div>`;
  }
  return `<div class="pick">
    <span class="pick__label">${esc(label)} task</span>
    <span class="pick__points">${formatPoints(pick.points)}<small> pts</small></span>
    <p class="pick__title">${esc(pick.title)}</p>
    <p class="pick__meta">${pick.episodeNumber != null ? `Episode ${esc(pick.episodeNumber)}` : 'Episode scores'}</p>
  </div>`;
}

function profileMarkup(state, entry) {
  const person = state.people.find((item) => item.id === entry.personId);
  const name = entry.name || (person && person.name) || 'Unnamed contestant';
  const team = teamForPerson(state, entry.personId);
  const history = profileHistory(state, entry.personId);
  const picks = personTaskPicks(state, entry.personId);
  const firsts = num(entry.firsts);
  const streak = num(entry.currentStreak);
  const best = num(entry.bestStreak);
  const scored = num(entry.episodesScored);
  const total = state.people.length || 1;

  return `
    <header class="profile__head">
      <div class="profile__identity">
        ${avatarMarkup(name, person ? person.photoUrl : '', { large: true, color: personColor(state, entry.personId) })}
        <div class="profile__names">
          <p class="eyebrow">Player profile</p>
          <h2 id="profile-name">${esc(name)}</h2>
          <p class="profile__meta">
            ${team ? esc(team.name) : 'No team'} · Rank ${num(entry.rank)} of ${total} ·
            ${formatPoints(entry.points)} pts
          </p>
        </div>
      </div>
      <button type="button" class="profile-close icon-btn" aria-label="Close profile">×</button>
    </header>

    <div class="profile__body">
      <dl class="profile__stats">
        <div>
          <dt>Episodes scored</dt>
          <dd>${scored}</dd>
        </div>
        <div>
          <dt>Episode wins</dt>
          <dd>${firsts}</dd>
        </div>
        <div>
          <dt>Current streak</dt>
          <dd>${streak}${best > streak && best > 1 ? `<small>best ${best}</small>` : ''}</dd>
        </div>
      </dl>

      <section class="profile__section" aria-labelledby="profile-history">
        <h3 id="profile-history">Episode by episode</h3>
        ${sparkline(history)}
      </section>

      <section class="profile__section" aria-labelledby="profile-picks">
        <h3 id="profile-picks">Best &amp; worst task</h3>
        <div class="profile__picks">
          ${pickCard('Best', picks.best)}
          ${picks.single ? '<div class="pick pick--empty"><span class="pick__label">Worst task</span><p>Only one task on record.</p></div>' : pickCard('Worst', picks.worst)}
        </div>
      </section>
    </div>

    <footer class="profile__foot">
      <p class="hint">Derived from the public scores — nothing extra is stored.</p>
      <button type="button" class="btn btn--ghost btn--sm profile-close">Close</button>
    </footer>
  `;
}

/* ---------- live / TV mode ---------- */

const liveState = {
  timer: 0,
  polling: false,
  visibleBound: false
};

function liveShell() {
  return `
    <div class="live-shell" id="live-shell">
      <header class="live-head">
        <p class="live-brand"><span class="live-seal" aria-hidden="true">TM</span> Taskmaster Points</p>
        <p class="live-status">
          <span class="live-dot" aria-hidden="true"></span>
          <span id="live-clock">Connecting…</span>
        </p>
      </header>

      <div class="live-title">
        <p class="live-eyebrow" id="live-episode">Series standings</p>
        <h1 class="live-heading" id="live-heading">The points table</h1>
      </div>

      <div class="live-grid">
        <section class="live-col" aria-labelledby="live-teams-title">
          <h2 class="live-col__title" id="live-teams-title">Teams</h2>
          <ol class="live-list" id="live-teams"></ol>
        </section>
        <section class="live-col" aria-labelledby="live-scores-title">
          <h2 class="live-col__title" id="live-scores-title">Latest task scores</h2>
          <div class="live-matrix-wrap" id="live-scores"></div>
        </section>
      </div>

      <footer class="live-foot">
        <p>Refreshes every 10 seconds.</p>
        <a href="/">The full board →</a>
      </footer>
    </div>
  `;
}

function liveEntries(state) {
  const scored = state.scores.length > 0;

  const teams = state.leaderboard.teams.map((entry) => ({
    key: `team:${entry.teamId}`,
    rank: num(entry.rank),
    name: entry.name || 'Unnamed team',
    points: num(entry.totalPoints),
    firsts: num(entry.firsts),
    leader: scored && num(entry.rank) === 1 && num(entry.totalPoints) > 0
  }));

  const markTies = (list) => {
    const counts = new Map();
    for (const row of list) counts.set(row.points, (counts.get(row.points) || 0) + 1);
    for (const row of list) row.tied = (counts.get(row.points) || 0) > 1;
    return list;
  };

  return { teams: markTies(teams) };
}

/* A task-by-team grid for the live view: the newest tasks that earned points
   become rows, every team in standings order becomes a column. A cell is the
   team's direct score for the task plus the scores of that team's members, the
   same sums the standings use. */
function taskScoreMatrix(state, limit = 6) {
  const teams = state.leaderboard.teams.map((entry) => ({
    id: entry.teamId,
    name: entry.name || 'Unnamed team',
    members: new Set(entry.memberIds || [])
  }));
  const teamIds = new Set(teams.map((team) => team.id));

  const order = new Map(sortedEpisodes(state).map((episode, index) => [episode.id, index]));
  const tasks = new Map();
  for (const episode of state.episodes) {
    (episode.tasks || []).forEach((task, index) => {
      tasks.set(task.id, {
        id: task.id,
        title: task.title || 'Untitled task',
        episodeNumber: num(episode.number),
        order: order.has(episode.id) ? order.get(episode.id) : -1,
        index
      });
    });
  }

  const cells = new Map();
  for (const score of state.scores) {
    if (score.taskId == null) continue;
    const task = tasks.get(score.taskId);
    if (!task) continue;
    const points = num(score.points);
    if (points === 0) continue;

    if (!cells.has(task.id)) cells.set(task.id, new Map());
    const row = cells.get(task.id);

    if (score.teamId != null) {
      if (teamIds.has(score.teamId)) row.set(score.teamId, (row.get(score.teamId) || 0) + points);
    } else if (score.personId != null) {
      for (const team of teams) {
        if (!team.members.has(score.personId)) continue;
        row.set(team.id, (row.get(team.id) || 0) + points);
      }
    }
  }

  const rows = [...tasks.values()]
    .filter((task) => cells.has(task.id))
    .sort((a, b) => b.order - a.order || b.index - a.index)
    .slice(0, limit)
    .map((task) => ({
      key: `task:${task.id}`,
      episodeNumber: task.episodeNumber,
      title: task.title,
      points: teams.map((team) => cells.get(task.id).get(team.id) || 0)
    }));

  return { teams, rows };
}

function liveRowMarkup(entry) {
  const classes = ['live-row'];
  if (entry.leader) classes.push('is-leader');
  if (entry.points < 0) classes.push('is-negative');
  const sub = entry.firsts
    ? `<small class="live-sub">${entry.firsts} ${entry.firsts === 1 ? 'win' : 'wins'}</small>`
    : '';
  return `<li class="${classes.join(' ')}" data-live-key="${esc(entry.key)}">
    <span class="live-rank">${entry.rank}${entry.tied ? '=' : ''}</span>
    <span class="live-name" data-label="${esc(entry.name)}|${entry.firsts}">${esc(entry.name)}${sub}</span>
    <span class="live-points">${formatPoints(entry.points)}</span>
  </li>`;
}

function paintLiveRow(node, entry) {
  const classes = ['live-row'];
  if (entry.leader) classes.push('is-leader');
  if (entry.points < 0) classes.push('is-negative');
  node.className = classes.join(' ');

  const rank = node.querySelector('.live-rank');
  if (rank) rank.textContent = `${entry.rank}${entry.tied ? '=' : ''}`;

  const name = node.querySelector('.live-name');
  const label = `${entry.name}|${entry.firsts}`;
  if (name && name.dataset.label !== label) {
    name.dataset.label = label;
    name.innerHTML = `${esc(entry.name)}${entry.firsts
      ? `<small class="live-sub">${entry.firsts} ${entry.firsts === 1 ? 'win' : 'wins'}</small>`
      : ''}`;
  }

  const points = node.querySelector('.live-points');
  if (points) points.textContent = formatPoints(entry.points);
}

function liveMatrixMarkup(matrix) {
  if (!matrix.rows.length || !matrix.teams.length) {
    return '<p class="live-empty">No task scores yet.</p>';
  }

  const head = matrix.teams
    .map((team) => `<th scope="col">${esc(team.name)}</th>`)
    .join('');

  const body = matrix.rows.map((row) => {
    const cells = row.points.map((points) => {
      const cls = points < 0 ? ' is-negative' : points === 0 ? ' is-zero' : '';
      return `<td class="live-matrix__points${cls}">${points === 0 ? '–' : formatPoints(points)}</td>`;
    }).join('');
    return `<tr>
      <th scope="row" class="live-matrix__task"><span class="live-matrix__ep">E${esc(row.episodeNumber)}</span> <span class="live-matrix__title">${esc(row.title)}</span></th>
      ${cells}
    </tr>`;
  }).join('');

  return `<table class="live-matrix" style="--live-cols:${matrix.teams.length}">
    <thead>
      <tr><th scope="col" class="live-matrix__corner">Task</th>${head}</tr>
    </thead>
    <tbody>${body}</tbody>
  </table>`;
}

/* Updates rows in place and animates them into their new order. Falls back to
   a plain rebuild when the cast changed, so nothing ever plays a broken
   transition. */
function animateLiveList(host, entries) {
  if (!host) return;

  if (!entries.length) {
    host.innerHTML = '<li class="live-empty">No scores on the board yet.</li>';
    return;
  }

  const existing = new Map();
  for (const node of host.querySelectorAll('[data-live-key]')) {
    existing.set(node.dataset.liveKey, node);
  }

  const rebuild = existing.size !== entries.length ||
    entries.some((entry) => !existing.has(entry.key));

  if (rebuild) {
    host.innerHTML = entries.map(liveRowMarkup).join('');
    return;
  }

  const reduce = prefersReducedMotion();
  const before = new Map();
  if (!reduce) {
    for (const [key, node] of existing) before.set(key, node.getBoundingClientRect().top);
  }

  for (const entry of entries) {
    const node = existing.get(entry.key);
    paintLiveRow(node, entry);
    host.appendChild(node);
  }

  if (reduce) return;

  for (const [key, node] of existing) {
    const delta = (before.get(key) || 0) - node.getBoundingClientRect().top;
    if (!delta) continue;
    node.style.transition = 'none';
    node.style.transform = `translateY(${delta.toFixed(1)}px)`;
    requestAnimationFrame(() => {
      node.style.transition = 'transform 520ms cubic-bezier(0.2, 0.7, 0.2, 1)';
      node.style.transform = '';
    });
  }
}

function updateLive(state) {
  const dashboard = document.getElementById('dashboard');
  if (!dashboard) return;
  if (!document.getElementById('live-shell')) dashboard.innerHTML = liveShell();

  const episodes = sortedEpisodes(state);
  const scored = episodes.filter((episode) =>
    state.scores.some((score) => score.episodeId === episode.id)
  );
  const latest = scored.length ? scored[scored.length - 1] : null;

  const eyebrow = document.getElementById('live-episode');
  if (eyebrow) {
    eyebrow.textContent = scored.length
      ? `Series standings · ${scored.length} ${scored.length === 1 ? 'episode' : 'episodes'} scored`
      : 'Series standings';
  }

  const heading = document.getElementById('live-heading');
  if (heading) {
    heading.textContent = latest
      ? `After Episode ${latest.number}${latest.name ? ` — ${latest.name}` : ''}`
      : 'Waiting for the first task';
  }

  const entries = liveEntries(state);
  animateLiveList(document.getElementById('live-teams'), entries.teams);

  const scores = document.getElementById('live-scores');
  if (scores) scores.innerHTML = liveMatrixMarkup(taskScoreMatrix(state));
}

function setLiveStatus(ok, at) {
  const status = document.querySelector('.live-status');
  const clock = document.getElementById('live-clock');
  if (status) status.classList.toggle('is-stale', !ok);
  if (clock) {
    clock.textContent = ok
      ? `Updated ${formatClock(at || new Date())}`
      : 'Reconnecting…';
  }
}

function startLivePolling() {
  if (liveState.timer || liveState.polling) return;
  liveState.polling = true;

  liveState.timer = window.setInterval(async () => {
    if (document.hidden) return;
    try {
      const next = await fetchState();
      pageState.data = next;
      updateLive(next);
      setLiveStatus(true);
    } catch (error) {
      setLiveStatus(false);
    }
  }, 10000);

  if (!liveState.visibleBound) {
    liveState.visibleBound = true;
    document.addEventListener('visibilitychange', async () => {
      if (document.hidden || pageState.mode !== 'live') return;
      try {
        const next = await fetchState();
        pageState.data = next;
        updateLive(next);
        setLiveStatus(true);
      } catch (error) {
        setLiveStatus(false);
      }
    });
  }
}

function startLive(state) {
  const dashboard = document.getElementById('dashboard');
  if (!dashboard) return;
  updateLive(state);
  startLivePolling();
}

function showLiveError(message) {
  const dashboard = document.getElementById('dashboard');
  if (!dashboard) return;
  dashboard.innerHTML = `
    <div class="live-shell">
      <div class="live-error">
        <p class="live-eyebrow">Live standings</p>
        <h1 class="live-heading">The board is offline</h1>
        <p>${esc(message)}</p>
        <p><a class="btn btn--ghost btn--sm" href="/">Open the full board</a></p>
      </div>
    </div>
  `;
  setLiveStatus(false);
  startLivePolling();
}

/* ---------- episode recap ---------- */

function recapMissing(message, kind = 'episode') {
  const season = kind === 'season';
  return `
    <div class="recap-hold">
      <p class="eyebrow">${season ? 'Season recap' : 'Episode recap'}</p>
      <h1>${season ? 'The season is missing' : 'That episode is missing'}</h1>
      <p>${esc(message || 'The recap could not be found. It may have been deleted.')}</p>
      <p><a class="btn btn--ghost" href="/">← Back to the points table</a></p>
    </div>
  `;
}

function rankSnapshot(pointsById, people) {
  const list = people
    .map((person) => ({
      id: person.id,
      name: person.name || '',
      points: pointsById.get(person.id) || 0
    }))
    .sort((a, b) => b.points - a.points || a.name.localeCompare(b.name));

  const ranks = new Map();
  let rank = 0;
  let previous = null;
  list.forEach((row, index) => {
    if (previous === null || row.points !== previous) rank = index + 1;
    previous = row.points;
    ranks.set(row.id, rank);
  });
  return ranks;
}

function recapStandings(state, episode) {
  const episodes = sortedEpisodes(state);
  const index = episodes.findIndex((item) => item.id === episode.id);
  const distribution = new Map(state.episodeDistribution.map((row) => [row.episodeId, row.points]));
  const before = new Map(state.people.map((person) => [person.id, 0]));
  const after = new Map(state.people.map((person) => [person.id, 0]));

  for (let step = 0; step < episodes.length; step += 1) {
    const points = distribution.get(episodes[step].id) || {};
    for (const person of state.people) {
      const value = num(points[String(person.id)]);
      if (step < index) before.set(person.id, before.get(person.id) + value);
      if (step <= index) after.set(person.id, after.get(person.id) + value);
    }
  }

  const beforeRanks = rankSnapshot(before, state.people);
  const afterRanks = rankSnapshot(after, state.people);
  const showMovement = index > 0;

  return state.people.map((person) => {
    const gain = num((distribution.get(episode.id) || {})[String(person.id)]);
    const rankBefore = beforeRanks.get(person.id) || 0;
    const rankAfter = afterRanks.get(person.id) || 0;
    return {
      id: person.id,
      name: person.name || 'Unnamed contestant',
      gain,
      total: after.get(person.id) || 0,
      rankAfter,
      delta: showMovement ? rankBefore - rankAfter : 0,
      showMovement
    };
  }).sort((a, b) =>
    a.rankAfter - b.rankAfter || b.total - a.total || a.name.localeCompare(b.name)
  );
}

function moveBadge(row) {
  if (!row.showMovement) return '<span class="move move--flat">—</span>';
  if (row.delta > 0) {
    return `<span class="move move--up"><span aria-hidden="true">↑${row.delta}</span>` +
      `<span class="sr-only">Moved up ${row.delta} ${row.delta === 1 ? 'place' : 'places'}</span></span>`;
  }
  if (row.delta < 0) {
    const places = Math.abs(row.delta);
    return `<span class="move move--down"><span aria-hidden="true">↓${places}</span>` +
      `<span class="sr-only">Moved down ${places} ${places === 1 ? 'place' : 'places'}</span></span>`;
  }
  return '<span class="move move--flat"><span aria-hidden="true">=</span><span class="sr-only">No change</span></span>';
}

function recapStandouts(state, episode, distribution, teamDistribution) {
  const individualPoints = distribution ? distribution.points : {};
  const teamPoints = teamDistribution ? teamDistribution.points : {};

  const people = state.leaderboard.individuals.map((entry) => ({
    id: entry.personId,
    name: entry.name || 'Unnamed contestant',
    photoUrl: (state.people.find((person) => person.id === entry.personId) || {}).photoUrl || '',
    points: num(individualPoints[String(entry.personId)])
  }));
  const bestPoints = people.reduce((max, row) => Math.max(max, row.points), 0);
  const winners = bestPoints > 0 ? people.filter((row) => row.points === bestPoints) : [];

  const teams = state.teams.map((team) => ({
    id: team.id,
    name: team.name || 'Unnamed team',
    points: num(teamPoints[String(team.id)])
  }));
  const bestTeamPoints = teams.reduce((max, row) => Math.max(max, row.points), 0);
  const teamWinners = bestTeamPoints > 0 ? teams.filter((row) => row.points === bestTeamPoints) : [];

  let bestTask = null;
  for (const score of state.scores.filter((entry) => entry.episodeId === episode.id)) {
    if (bestTask && score.points <= bestTask.points) continue;
    const person = score.personId != null
      ? state.people.find((item) => item.id === score.personId)
      : null;
    const team = score.teamId != null
      ? state.teams.find((item) => item.id === score.teamId)
      : null;
    const task = score.taskId != null
      ? episode.tasks.find((item) => item.id === score.taskId)
      : null;
    bestTask = {
      points: score.points,
      name: (person && person.name) || (team && team.name) || 'Someone',
      task: task && task.title ? task.title : 'Episode scores'
    };
  }

  if (bestTask && bestTask.points <= 0) bestTask = null;

  return { winners, bestPoints, teamWinners, bestTeamPoints, bestTask };
}

function renderRecap(state) {
  const params = new URLSearchParams(window.location.search);
  if (params.get('recap') === 'season') {
    renderSeasonRecap(state);
    return;
  }

  const dashboard = document.getElementById('dashboard');
  const id = num(params.get('recap'));
  const episode = state.episodes.find((item) => item.id === id);

  if (!dashboard) return;
  if (!episode) {
    dashboard.innerHTML = recapMissing('That episode ID is not on the board.');
    return;
  }

  document.title = `Episode ${episode.number} recap — Taskmaster Points`;

  const scores = state.scores.filter((score) => score.episodeId === episode.id);
  const distribution = state.episodeDistribution.find((row) => row.episodeId === episode.id);
  const teamDistribution = state.teamEpisodeDistribution.find((row) => row.episodeId === episode.id);
  const standings = recapStandings(state, episode);
  const standout = recapStandouts(state, episode, distribution, teamDistribution);
  const date = formatDate(episode.playedOn);

  const winners = standout.winners.length
    ? `<ul class="recap-winners">${standout.winners.map((row) => `
        <li class="recap-winner">
          ${avatarMarkup(row.name, row.photoUrl, { color: personColor(state, row.id) })}
          <span class="recap-winner__name">${esc(row.name)}</span>
          <span class="recap-winner__pts">${formatPoints(row.points)}<small>pts</small></span>
        </li>
      `).join('')}</ul>`
    : '<p class="empty-inline">No points were awarded in this episode.</p>';

  const teamLine = standout.teamWinners.length
    ? `Top team: ${standout.teamWinners.map((row) => esc(row.name)).join(' & ')} with ` +
      `${formatPoints(standout.bestTeamPoints)} points.`
    : '';
  const taskLine = standout.bestTask
    ? `Highest single score: ${esc(standout.bestTask.name)} — ` +
      `${formatPoints(standout.bestTask.points)} on ${esc(standout.bestTask.task)}.`
    : '';

  const tableRows = standings.map((row) => `
    <tr>
      <td class="recap-pos">${row.rankAfter}</td>
      <th scope="row">${esc(row.name)}</th>
      <td class="recap-gain">${row.gain ? formatSigned(row.gain) : '—'}</td>
      <td class="recap-total">${formatPoints(row.total)}</td>
      <td>${moveBadge(row)}</td>
    </tr>
  `).join('');

  dashboard.innerHTML = `
    <article class="recap">
      <header class="recap__head">
        <p class="eyebrow">Episode recap · Taskmaster Points</p>
        <h1>Episode ${esc(episode.number)}${episode.name ? `<span>${esc(episode.name)}</span>` : ''}</h1>
        <p class="recap__meta">
          ${date ? `${esc(date)} · ` : ''}${episode.tasks.length} ${episode.tasks.length === 1 ? 'task' : 'tasks'} ·
          ${scores.length} ${scores.length === 1 ? 'score' : 'scores'}
        </p>
        <div class="recap__actions">
          <a class="btn btn--ghost btn--sm" href="/">← Back to the board</a>
          <button type="button" class="btn btn--ghost btn--sm" id="recap-copy">Copy link</button>
          <button type="button" class="btn btn--ghost btn--sm" id="recap-print">Print / save PDF</button>
          <a class="btn btn--ghost btn--sm" href="/?recap=season">Full season recap →</a>
        </div>
      </header>

      <div class="recap-grid">
        <section class="panel recap-block" aria-labelledby="recap-result-title">
          <h2 id="recap-result-title">Standout performers</h2>
          <p class="recap-block__lede">Who took this episode, and the biggest single score.</p>
          ${winners}
          ${(teamLine || taskLine)
            ? `<p class="recap-note">${[teamLine, taskLine].filter(Boolean).join(' ')}</p>`
            : ''}
        </section>

        <section class="panel recap-block" aria-labelledby="recap-move-title">
          <h2 id="recap-move-title">Standings after the episode</h2>
          <p class="recap-block__lede">Position change from just before this episode.</p>
          <div class="table-scroll">
            <table class="recap-table">
              <caption class="recap-table__caption">Standings after Episode ${esc(episode.number)}</caption>
              <thead>
                <tr>
                  <th scope="col">Pos</th>
                  <th scope="col">Player</th>
                  <th scope="col">Episode</th>
                  <th scope="col">Total</th>
                  <th scope="col">Move</th>
                </tr>
              </thead>
              <tbody>${tableRows}</tbody>
            </table>
          </div>
        </section>
      </div>

      <section class="panel recap-scorecard" aria-labelledby="recap-tasks-title">
        <div class="recap-block">
          <h2 id="recap-tasks-title">Task by task</h2>
          <p class="recap-block__lede">Every score from the final board, task by task.</p>
        </div>
        ${scores.length
          ? renderScoreTable(state, episode, scores)
          : '<p class="empty-inline">No scores were recorded for this episode.</p>'}
      </section>

      <p class="recap-foot">Generated from the public board · Taskmaster Points</p>
    </article>
  `;

  bindRecapActions();
}

/* ---------- season recap ---------- */

function seasonRanks(rows, pointsOf) {
  let rank = 0;
  let previous = null;
  return rows.map((row, index) => {
    const points = pointsOf(row);
    if (index === 0 || points !== previous) rank = index + 1;
    previous = points;
    return { ...row, rank };
  });
}

function seasonChampions(state) {
  const photos = new Map(state.people.map((person) => [person.id, person.photoUrl || '']));
  const teamPhotos = new Map(state.teams.map((team) => [team.id, team.photoUrl || '']));

  const individuals = seasonRanks(
    state.leaderboard.individuals.map((row) => ({
      id: row.personId,
      name: row.name || 'Unnamed contestant',
      points: num(row.points),
      firsts: num(row.firsts),
      photoUrl: photos.get(row.personId) || ''
    })),
    (row) => row.points
  );

  const teams = state.leaderboard.teams.map((row) => ({
    id: row.teamId,
    name: row.name || 'Unnamed team',
    points: num(row.totalPoints),
    firsts: num(row.firsts),
    rank: num(row.rank) || 1,
    photoUrl: teamPhotos.get(row.teamId) || ''
  }));

  const bestPersonPoints = individuals.reduce((max, row) => Math.max(max, row.points), 0);
  const personWinners = bestPersonPoints > 0
    ? individuals.filter((row) => row.rank === 1 && row.points === bestPersonPoints)
    : [];

  const bestTeamPoints = teams.reduce((max, row) => Math.max(max, row.points), 0);
  const teamWinners = bestTeamPoints > 0
    ? teams.filter((row) => row.rank === 1 && row.points === bestTeamPoints)
    : [];

  const order = new Map(sortedEpisodes(state).map((episode, index) => [episode.id, index]));
  const taskById = new Map();
  for (const episode of state.episodes) {
    for (const task of episode.tasks || []) taskById.set(task.id, { task, episode });
  }
  const peopleById = new Map(state.people.map((person) => [person.id, person]));
  const teamsById = new Map(state.teams.map((team) => [team.id, team]));

  let best = null;
  for (const score of state.scores) {
    if (score.taskId == null) continue;
    const points = num(score.points);
    if (points <= 0) continue;
    const found = taskById.get(score.taskId);
    if (!found) continue;

    const person = score.personId != null ? peopleById.get(score.personId) : null;
    const team = score.teamId != null ? teamsById.get(score.teamId) : null;
    const candidate = {
      points,
      name: (person && person.name) || (team && team.name) ||
        (person ? 'Unnamed contestant' : team ? 'Unnamed team' : 'Someone'),
      task: found.task.title || 'Untitled task',
      episodeNumber: num(found.episode.number),
      order: order.has(found.episode.id) ? order.get(found.episode.id) : -1
    };

    if (!best || candidate.points > best.points ||
      (candidate.points === best.points && candidate.order > best.order)) {
      best = candidate;
    }
  }

  return { individuals, teams, personWinners, teamWinners, best };
}

function renderSeasonRecap(state) {
  const dashboard = document.getElementById('dashboard');
  if (!dashboard) return;

  const episodes = sortedEpisodes(state);
  if (!episodes.length) {
    dashboard.innerHTML = recapMissing('No episodes have been played yet.', 'season');
    return;
  }

  document.title = 'Season recap — Taskmaster Points';

  const taskCount = episodes.reduce((total, episode) => total + (episode.tasks || []).length, 0);
  const firstDate = formatDate(episodes[0].playedOn);
  const lastDate = formatDate(episodes[episodes.length - 1].playedOn);
  const range = firstDate && lastDate
    ? (firstDate === lastDate ? firstDate : `${firstDate} – ${lastDate}`)
    : '';

  const meta = [
    `${episodes.length} ${episodes.length === 1 ? 'episode' : 'episodes'}`,
    `${taskCount} ${taskCount === 1 ? 'task' : 'tasks'}`,
    `${state.scores.length} ${state.scores.length === 1 ? 'score' : 'scores'}`,
    range
  ].filter(Boolean).map(esc).join(' · ');

  const champions = seasonChampions(state);

  const winnerList = (rows, decorate, empty) => (rows.length
    ? `<ul class="recap-winners">${rows.map((row) => `
        <li class="recap-winner">
          ${avatarMarkup(row.name, row.photoUrl, decorate(row))}
          <span class="recap-winner__name">${esc(row.name)}</span>
          <span class="recap-winner__pts">${formatPoints(row.points)}<small>pts</small></span>
        </li>`).join('')}</ul>`
    : `<p class="empty-inline">${esc(empty)}</p>`);

  const bestScore = champions.best
    ? `<p class="recap-season__value">${esc(champions.best.name)}</p>
      <p class="recap-season__note">${formatPoints(champions.best.points)} points · E${esc(champions.best.episodeNumber)} · ${esc(champions.best.task)}</p>`
    : '<p class="empty-inline">No task scores have been recorded.</p>';

  const teamRows = champions.teams.length
    ? champions.teams.map((row) => `
        <tr>
          <td class="recap-pos">${row.rank}</td>
          <th scope="row">${esc(row.name)}</th>
          <td class="recap-total">${formatPoints(row.points)}</td>
          <td class="recap-gain">${formatPoints(row.firsts)}</td>
        </tr>`).join('')
    : '';

  const peopleRows = champions.individuals.length
    ? champions.individuals.map((row) => `
        <tr>
          <td class="recap-pos">${row.rank}</td>
          <th scope="row">${esc(row.name)}</th>
          <td class="recap-total">${formatPoints(row.points)}</td>
          <td class="recap-gain">${formatPoints(row.firsts)}</td>
        </tr>`).join('')
    : '';

  const episodeWinner = (episode) => {
    const rows = state.leaderboard.individuals.map((entry) => ({
      name: entry.name || 'Unnamed contestant',
      points: distributionValue(state.episodeDistribution, episode.id, entry.personId)
    }));
    const best = rows.reduce((max, row) => Math.max(max, row.points), 0);
    if (best <= 0) return null;
    return { points: best, names: rows.filter((row) => row.points === best).map((row) => row.name) };
  };

  const episodeTeamWinner = (episode) => {
    const rows = state.leaderboard.teams.map((entry) => ({
      name: entry.name || 'Unnamed team',
      points: distributionValue(state.teamEpisodeDistribution, episode.id, entry.teamId)
    }));
    const best = rows.reduce((max, row) => Math.max(max, row.points), 0);
    if (best <= 0) return null;
    return { points: best, names: rows.filter((row) => row.points === best).map((row) => row.name) };
  };

  const episodeRows = episodes.map((episode) => {
    const person = episodeWinner(episode);
    const team = episodeTeamWinner(episode);
    const date = formatDate(episode.playedOn);
    return `
      <tr>
        <td class="recap-pos">E${esc(episode.number)}</td>
        <th scope="row"><a href="/?recap=${episode.id}">${esc(episode.name || `Episode ${episode.number}`)}</a></th>
        <td>${esc(date || '—')}</td>
        <td>${person
          ? `${person.names.map(esc).join(' & ')} <span class="recap-gain">(${formatPoints(person.points)})</span>`
          : '—'}</td>
        <td>${team
          ? `${team.names.map(esc).join(' & ')} <span class="recap-gain">(${formatPoints(team.points)})</span>`
          : '—'}</td>
      </tr>`;
  }).join('');

  const scoreBlocks = episodes
    .map((episode) => ({
      episode,
      scores: state.scores.filter((score) => score.episodeId === episode.id)
    }))
    .filter((entry) => entry.scores.length)
    .map(({ episode, scores }) => `
      <section class="panel recap-season__episode" aria-labelledby="season-episode-${episode.id}">
        <div class="recap-block recap-season__episode-head">
          <h3 id="season-episode-${episode.id}">E${esc(episode.number)}${episode.name ? ` — ${esc(episode.name)}` : ''}</h3>
          <a class="btn btn--ghost btn--sm" href="/?recap=${episode.id}">Episode recap →</a>
        </div>
        ${renderScoreTable(state, episode, scores)}
      </section>`)
    .join('');

  dashboard.innerHTML = `
    <article class="recap">
      <header class="recap__head">
        <p class="eyebrow">Season recap · Taskmaster Points</p>
        <h1>The season in review</h1>
        <p class="recap__meta">${meta}</p>
        <div class="recap__actions">
          <a class="btn btn--ghost btn--sm" href="/">← Back to the board</a>
          <button type="button" class="btn btn--ghost btn--sm" id="recap-copy">Copy link</button>
          <button type="button" class="btn btn--ghost btn--sm" id="recap-print">Print / save PDF</button>
        </div>
      </header>

      <section class="panel recap-block" aria-labelledby="season-champions-title">
        <h2 id="season-champions-title">Champions</h2>
        <p class="recap-block__lede">The season's winners and the biggest single task score.</p>
        <div class="recap-season__champ-grid">
          <div class="recap-season__champ">
            <p class="recap-season__label">Individual</p>
            ${winnerList(champions.personWinners, (row) => ({ color: personColor(state, row.id) }),
              'No individual points have been awarded yet.')}
          </div>
          <div class="recap-season__champ">
            <p class="recap-season__label">Team</p>
            ${winnerList(champions.teamWinners, (row) => ({ team: true, color: teamColor(state, row.id) }),
              'No team points have been awarded yet.')}
          </div>
          <div class="recap-season__champ">
            <p class="recap-season__label">Highest single task score</p>
            ${bestScore}
          </div>
        </div>
      </section>

      <section class="recap-season__section" aria-labelledby="season-standings-title">
        <h2 class="recap-season__title" id="season-standings-title">Final standings</h2>
        <div class="recap-season__tables">
          <div class="panel recap-block">
            <h3>Teams</h3>
            ${teamRows
              ? `<div class="table-scroll"><table class="recap-table">
                  <caption class="recap-table__caption">Team standings</caption>
                  <thead><tr><th scope="col">Pos</th><th scope="col">Team</th><th scope="col">Points</th><th scope="col">Wins</th></tr></thead>
                  <tbody>${teamRows}</tbody>
                </table></div>`
              : '<p class="empty-inline">No teams are on the board.</p>'}
          </div>
          <div class="panel recap-block">
            <h3>Contestants</h3>
            ${peopleRows
              ? `<div class="table-scroll"><table class="recap-table">
                  <caption class="recap-table__caption">Individual standings</caption>
                  <thead><tr><th scope="col">Pos</th><th scope="col">Player</th><th scope="col">Points</th><th scope="col">Wins</th></tr></thead>
                  <tbody>${peopleRows}</tbody>
                </table></div>`
              : '<p class="empty-inline">No contestants are on the board.</p>'}
          </div>
        </div>
      </section>

      <section class="recap-season__section" aria-labelledby="season-episodes-title">
        <h2 class="recap-season__title" id="season-episodes-title">Episode by episode</h2>
        <div class="panel recap-block">
          <div class="table-scroll">
            <table class="recap-table recap-season__episodes-table">
              <caption class="recap-table__caption">Every episode, oldest first</caption>
              <thead>
                <tr>
                  <th scope="col">Ep</th>
                  <th scope="col">Episode</th>
                  <th scope="col">Date</th>
                  <th scope="col">Winner</th>
                  <th scope="col">Top team</th>
                </tr>
              </thead>
              <tbody>${episodeRows}</tbody>
            </table>
          </div>
        </div>
      </section>

      <section class="recap-season__section" aria-labelledby="season-tasks-title">
        <h2 class="recap-season__title" id="season-tasks-title">Task by task</h2>
        <div class="recap-season__episodes">
          ${scoreBlocks || '<p class="empty-inline">No scores have been recorded yet.</p>'}
        </div>
      </section>

      <p class="recap-foot">Generated from the public board · Taskmaster Points</p>
    </article>
  `;

  bindRecapActions();
}

async function copyText(text) {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch (error) {
    /* fall through to the older path */
  }

  try {
    const field = document.createElement('textarea');
    field.value = text;
    field.setAttribute('readonly', '');
    field.style.position = 'fixed';
    field.style.opacity = '0';
    document.body.appendChild(field);
    field.select();
    const copied = document.execCommand('copy');
    field.remove();
    return copied;
  } catch (error) {
    return false;
  }
}

function bindRecapActions() {
  const copy = document.getElementById('recap-copy');
  if (copy) {
    copy.addEventListener('click', async () => {
      const copied = await copyText(window.location.href);
      copy.textContent = copied ? 'Link copied' : 'Copy failed';
      window.setTimeout(() => { copy.textContent = 'Copy link'; }, 2200);
    });
  }

  const print = document.getElementById('recap-print');
  if (print) print.addEventListener('click', () => window.print());
}

/* ---------- episode deep links ---------- */

function episodeIdFromLocation() {
  const params = new URLSearchParams(window.location.search);
  const raw = params.get('episode');
  if (raw != null && /^[1-9]\d*$/.test(raw)) return num(raw);
  const hash = String(window.location.hash || '').match(/^#episode-([1-9]\d*)$/);
  return hash ? num(hash[1]) : null;
}

function writeEpisodeToLocation(id, options = {}) {
  if (pageState.mode !== 'board') return;
  let url;
  try {
    url = new URL(window.location.href);
  } catch (error) {
    return;
  }
  if (id != null) url.searchParams.set('episode', String(id));
  else url.searchParams.delete('episode');
  if (/^#episode-\d+$/.test(url.hash)) url.hash = '';
  const next = `${url.pathname}${url.search}${url.hash}`;
  const current = `${window.location.pathname}${window.location.search}${window.location.hash}`;
  if (next === current) return;
  if (options.push) window.history.pushState({ episode: id }, '', url);
  else window.history.replaceState(window.history.state, '', url);
}

function applyEpisodeFromLocation() {
  if (pageState.mode !== 'board' || !pageState.data) return;
  const id = episodeIdFromLocation();
  if (id == null) return;
  if (!sortedEpisodes(pageState.data).some((episode) => episode.id === id)) return;
  pageState.selectedEpisodeId = id;
  pageState.breakdownView = 'episode';
}

function selectEpisode(id, options = {}) {
  if (!pageState.data) return;
  const exists = sortedEpisodes(pageState.data).some((episode) => episode.id === id);
  if (!exists) return;
  pageState.selectedEpisodeId = id;
  writeEpisodeToLocation(id, options);
  renderBreakdown(pageState.data);
}

function syncEpisodeFromLocation() {
  if (pageState.mode !== 'board' || !pageState.data) return;
  const id = episodeIdFromLocation();
  if (id == null) return;
  if (!sortedEpisodes(pageState.data).some((episode) => episode.id === id)) return;
  if (pageState.selectedEpisodeId === id && pageState.breakdownView === 'episode') return;
  pageState.selectedEpisodeId = id;
  pageState.breakdownView = 'episode';
  const host = document.getElementById('breakdown-host');
  if (!host) return;
  host.innerHTML = renderBreakdownSection(pageState.data);
  bindBreakdown();
  renderBreakdown(pageState.data);
}

/* ---------- footer version ---------- */

async function loadVersion() {
  const node = document.querySelector('[data-version]');
  if (!node) return;

  try {
    const response = await fetch('/api/version', {
      headers: { Accept: 'application/json' },
      credentials: 'same-origin',
      cache: 'no-store'
    });
    if (!response.ok) return;

    const payload = await response.json();
    const raw = payload && typeof payload.version === 'string' ? payload.version.trim() : '';
    const version = raw ? raw.replace(/^v/i, '').trim() : '';
    if (!version) return;
    node.textContent = `v${version.slice(0, 32)}`;
  } catch (error) {
    /* The version label is decoration; leave it out if the endpoint is missing. */
  }
}

/* ---------- boot ---------- */

function resolveMode() {
  const params = new URLSearchParams(window.location.search);
  if (params.get('view') === 'live') return 'live';
  if (params.get('recap')) return 'recap';
  if (params.get('episode') || /^#episode-\d+$/.test(window.location.hash)) return 'board';
  return 'board';
}

async function boot() {
  pageState.mode = resolveMode();

  if (pageState.mode === 'live') {
    document.body.classList.add('page--live');
    document.title = 'Live standings — Taskmaster Points';
  } else if (pageState.mode === 'recap') {
    document.body.classList.add('page--recap');
  }

  await loadState();

  if (pageState.mode === 'board') {
    bindDashboardDelegates();
    const player = new URLSearchParams(window.location.search).get('player');
    if (player) openProfile(num(player), { push: false, focus: false });
    window.addEventListener('popstate', onHistoryPop);
    window.addEventListener('hashchange', syncEpisodeFromLocation);
  }

  loadVersion();
}

boot();
