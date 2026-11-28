'use strict';

/* Taskmaster Points — public dashboard.
   Vanilla JS, no build step. All leaderboard ordering comes from the server. */

/* Chart inks stay inside the red / bone / grey family so the whole board
   reads as one stamp. Dashes take over once the tones run out. */
const PALETTE = [
  '#e63946', '#f2efe9', '#ff8b95', '#9a9a9a',
  '#c8102e', '#d9d4c8', '#b0646c', '#e6e3dc',
  '#ff5f6d', '#7d7d7d', '#e3a1a8', '#8c1a26'
];
const DASHES = ['7 4', '2 4', '11 5'];

const pageState = {
  data: null,
  selectedEpisodeId: null
};

const chartState = {
  hidden: new Set(),
  activeIndex: null,
  geo: null,
  wrap: null,
  ro: null,
  raf: 0,
  touchPinned: false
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

function sortedEpisodes(state) {
  return [...state.episodes].sort((a, b) => a.number - b.number || a.id - b.id);
}

function hasAnyData(state) {
  return state.people.length > 0 || state.teams.length > 0 ||
    state.episodes.length > 0 || state.scores.length > 0;
}

function colorIndexFor(state, personId) {
  const index = state.people.findIndex((person) => person.id === personId);
  return index >= 0 ? index : 0;
}

function colorFor(state, personId) {
  return PALETTE[colorIndexFor(state, personId) % PALETTE.length];
}

function dashFor(state, personId) {
  const index = colorIndexFor(state, personId);
  if (index < PALETTE.length) return '';
  return DASHES[(Math.floor(index / PALETTE.length) - 1) % DASHES.length];
}

function initials(name) {
  const parts = String(name == null ? '' : name).trim().split(/\s+/).filter(Boolean);
  if (!parts.length) return '?';
  const first = parts[0].charAt(0);
  const last = parts.length > 1 ? parts[parts.length - 1].charAt(0) : '';
  return (first + last).toUpperCase();
}

/* ---------- state normalisation ---------- */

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

  const leaderboardSource = source.leaderboard && typeof source.leaderboard === 'object'
    ? source.leaderboard
    : {};

  const leaderboard = {
    individuals: Array.isArray(leaderboardSource.individuals)
      ? leaderboardSource.individuals.filter(Boolean).map((entry) => ({
          personId: num(entry.personId),
          name: String(entry.name == null ? '' : entry.name),
          points: num(entry.points)
        }))
      : [],
    teams: Array.isArray(leaderboardSource.teams)
      ? leaderboardSource.teams.filter(Boolean).map((entry) => ({
          teamId: num(entry.teamId),
          name: String(entry.name == null ? '' : entry.name),
          points: num(entry.points)
        }))
      : []
  };

  const series = Array.isArray(source.series)
    ? source.series.filter(Boolean).map((entry) => {
        const points = {};
        if (entry.points && typeof entry.points === 'object') {
          for (const key of Object.keys(entry.points)) {
            if (Number.isFinite(Number(key))) points[String(Number(key))] = num(entry.points[key]);
          }
        }
        return {
          episodeId: num(entry.episodeId),
          number: num(entry.number),
          name: String(entry.name == null ? '' : entry.name),
          points
        };
      })
    : [];

  return { people, teams, episodes, scores, leaderboard, series };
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

  const stats = [
    [String(state.episodes.length), 'Episodes'],
    [String(state.people.length), 'Contestants'],
    [String(taskCount), 'Tasks'],
    [lastPlayed || '—', 'Last played']
  ];

  list.innerHTML = stats.map(([value, label]) => (
    `<li class="stat"><span class="stat__value">${esc(value)}</span><span class="stat__label">${esc(label)}</span></li>`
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
        <li><span class="n">1</span><span>Add the cast — people, then teams if the tasks call for them.</span></li>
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

  const teamSection = state.teams.length ? renderTeamsSection(state) : '';

  dashboard.innerHTML = `
    <div class="board-grid">
      ${renderLeaderboardSection(state)}
      <div class="board-col">
        ${renderChartSection(state)}
      </div>
    </div>
    ${teamSection}
    ${renderBreakdownSection(state)}
  `;

  ensureSelectedEpisode(state);
  const chartReady = initChart(state);
  bindBreakdown();
  if (chartReady) {
    requestAnimationFrame(() => drawChart(state));
  }
  renderBreakdown(state);
}

/* ---------- render: leaderboard ---------- */

function renderLeaderboardRows(state) {
  const entries = state.leaderboard.individuals;
  const counts = new Map();
  for (const entry of entries) {
    counts.set(entry.points, (counts.get(entry.points) || 0) + 1);
  }

  const maxPoints = Math.max(0, ...entries.map((entry) => entry.points));
  const hasScores = state.scores.length > 0;
  const scale = Math.max(1, maxPoints);

  let rank = 0;
  let previous = null;

  return entries.map((entry, index) => {
    if (previous === null || entry.points !== previous) rank = index + 1;
    previous = entry.points;

    const tied = (counts.get(entry.points) || 0) > 1;
    const winner = hasScores && maxPoints > 0 && entry.points === maxPoints;
    const width = entry.points > 0 ? Math.max(2, (entry.points / scale) * 100) : 0;
    const name = entry.name || 'Unnamed contestant';
    const color = colorFor(state, entry.personId);

    return `
      <li class="rank-row${winner ? ' is-winner' : ''}${entry.points < 0 ? ' is-negative' : ''}">
        <span class="rank-num" aria-hidden="true">${rank}${tied ? '=' : ''}</span>
        <span class="sr-only">Rank ${rank}${tied ? ', tied' : ''}.</span>
        <div class="rank-body">
          <div class="rank-name">
            <span class="avatar" style="--avatar-color:${color}" aria-hidden="true">${esc(initials(name))}</span>
            <span>${esc(name)}</span>
            ${winner ? `<span class="badge-leader">${tied ? 'Joint leader' : 'Leader'}</span>` : ''}
          </div>
          <div class="rank-bar" aria-hidden="true"><div class="rank-bar__fill" style="width:${width.toFixed(2)}%"></div></div>
        </div>
        <div class="rank-points">${formatPoints(entry.points)}<small>pts</small></div>
      </li>
    `;
  }).join('');
}

function renderLeaderboardSection(state) {
  const entries = state.leaderboard.individuals;
  const body = entries.length
    ? `<div class="board-caption" aria-hidden="true"><span>Contestant</span><span>Series points</span></div>
       <ol class="rank-list">${renderLeaderboardRows(state)}</ol>`
    : '<div class="empty-inline"><strong>No contestants yet.</strong> Add the cast in the <a href="/admin">admin console</a>.</div>';

  const note = state.scores.length
    ? 'Team points also count towards every member’s individual total.'
    : 'No points have been awarded yet — the board is warming up.';

  return `
    <section class="section" aria-labelledby="leaderboard-title">
      <div class="section-head">
        <div>
          <p class="eyebrow">01 · Standings</p>
          <h2 id="leaderboard-title">The leaderboard</h2>
        </div>
        <p class="section-note">${esc(note)}</p>
      </div>
      <div class="panel leaderboard">${body}</div>
    </section>
  `;
}

/* ---------- render: teams ---------- */

function renderTeamsSection(state) {
  const teamById = new Map(state.teams.map((team) => [team.id, team]));
  const personById = new Map(state.people.map((person) => [person.id, person]));

  let entries = state.leaderboard.teams;
  if (!entries.length && state.teams.length) {
    entries = state.teams.map((team) => ({ teamId: team.id, name: team.name, points: 0 }));
  }

  const counts = new Map();
  for (const entry of entries) counts.set(entry.points, (counts.get(entry.points) || 0) + 1);

  const maxPoints = Math.max(0, ...entries.map((entry) => entry.points));
  const hasTeamScores = state.scores.some((score) => score.teamId != null);
  const scale = Math.max(1, maxPoints);

  let rank = 0;
  let previous = null;

  const cards = entries.map((entry, index) => {
    if (previous === null || entry.points !== previous) rank = index + 1;
    previous = entry.points;

    const team = teamById.get(entry.teamId);
    const members = team
      ? team.memberIds.map((id) => personById.get(id)).filter(Boolean).map((person) => person.name)
      : [];
    const memberText = members.length ? members.join(' · ') : 'No members assigned';
    const tied = (counts.get(entry.points) || 0) > 1;
    const winner = hasTeamScores && maxPoints > 0 && entry.points === maxPoints;
    const width = entry.points > 0 ? Math.max(2, (entry.points / scale) * 100) : 0;

    return `
      <article class="team-card${winner ? ' is-winner' : ''}${entry.points < 0 ? ' is-negative' : ''}">
        <div class="team-card__top">
          <span class="sr-only">Rank ${rank}${tied ? ', tied' : ''}.</span>
          <span class="team-rank" aria-hidden="true">${rank}${tied ? '=' : ''}</span>
          <h3 class="team-name">${esc(entry.name || 'Unnamed team')}</h3>
          <span class="team-points">${formatPoints(entry.points)}<span class="sr-only"> points</span></span>
        </div>
        <p class="team-members">${esc(memberText)}</p>
        <div class="rank-bar" aria-hidden="true"><div class="rank-bar__fill" style="width:${width.toFixed(2)}%"></div></div>
        ${winner ? `<span class="sr-only">Leading team.</span>` : ''}
      </article>
    `;
  }).join('');

  return `
    <section class="section section--teams" aria-labelledby="teams-title">
      <div class="section-head">
        <div>
          <p class="eyebrow">03 · Teams</p>
          <h2 id="teams-title">Team standings</h2>
        </div>
        <p class="section-note">Team tasks only. Members also earn these points individually.</p>
      </div>
      <div class="panel panel--flush"><div class="team-grid">${cards || '<div class="empty-inline">No team scores yet.</div>'}</div></div>
    </section>
  `;
}

/* ---------- render: chart shell ---------- */

function renderLegendItems(state) {
  const totals = new Map(state.leaderboard.individuals.map((entry) => [entry.personId, entry.points]));
  const series = [...state.series].sort((a, b) => num(a.number) - num(b.number) || num(a.episodeId) - num(b.episodeId));
  const lastSeries = series.length ? series[series.length - 1] : null;

  const items = state.people.map((person) => {
    let total = totals.get(person.id);
    if (total == null && lastSeries && lastSeries.points) total = num(lastSeries.points[String(person.id)]);
    if (total == null) total = 0;
    return { person, total };
  }).sort((a, b) => b.total - a.total || a.person.name.localeCompare(b.person.name));

  return items.map(({ person, total }) => {
    const color = colorFor(state, person.id);
    const dash = dashFor(state, person.id);
    const swatchStyle = dash
      ? `background:repeating-linear-gradient(90deg, ${color} 0 4px, transparent 4px 6px)`
      : `background:${color}`;
    return `
      <button type="button" class="legend-item" data-person="${person.id}" aria-pressed="true"
              aria-label="${esc(person.name || 'Unnamed')}: ${formatPoints(total)} points">
        <span class="legend-swatch" style="${swatchStyle}" aria-hidden="true"></span>
        <span class="legend-name" title="${esc(person.name || 'Unnamed')}">${esc(person.name || 'Unnamed')}</span>
        <span class="legend-total">${formatPoints(total)}</span>
      </button>
    `;
  }).join('') + '<button type="button" class="legend-reset" id="legend-reset" hidden>Show all</button>';
}

function chartTable(state) {
  const episodes = [...state.series].sort((a, b) => num(a.number) - num(b.number));
  const header = state.people.map((person) => `<th scope="col">${esc(person.name || 'Unnamed')}</th>`).join('');
  const rows = episodes.map((episode) => {
    const cells = state.people.map((person) => {
      const value = episode.points ? num(episode.points[String(person.id)]) : 0;
      return `<td>${formatPoints(value)}</td>`;
    }).join('');
    const label = `Episode ${num(episode.number)}${episode.name ? `: ${esc(episode.name)}` : ''}`;
    return `<tr><th scope="row">${label}</th>${cells}</tr>`;
  }).join('');

  return `<table><caption>Cumulative points by episode</caption><thead><tr><th scope="col">Episode</th>${header}</tr></thead><tbody>${rows}</tbody></table>`;
}

function renderChartSection(state) {
  const canChart = state.people.length > 0 && state.series.length > 0;
  let body;

  if (!canChart) {
    let message;
    if (!state.episodes.length) {
      message = 'The chart draws itself once there is an episode.';
    } else if (!state.people.length) {
      message = 'Add contestants to start the race.';
    } else {
      message = 'Cumulative totals will appear here once scores are recorded.';
    }
    body = `<p class="empty-inline">${esc(message)} <a href="/admin">Open the admin console</a>.</p>`;
  } else {
    body = `
      <div class="legend" id="chart-legend" aria-label="Toggle contestant lines"></div>
      <div class="chart-wrap" id="chart-wrap" tabindex="0" role="group"
           aria-label="Cumulative points by episode"
           aria-describedby="chart-help"></div>
      <p class="chart-help" id="chart-help">Hover or tap the chart — or focus it and use ← and → — to read every total. Select a name in the legend to hide or show its line.</p>
      <p class="chart-note" id="chart-note" hidden></p>
      <div class="sr-only">${chartTable(state)}</div>
    `;
  }

  return `
    <section class="section" aria-labelledby="chart-title">
      <div class="section-head">
        <div>
          <p class="eyebrow">02 · Cumulative</p>
          <h2 id="chart-title">The longer game</h2>
        </div>
        <p class="section-note">Points after each episode. Every line is one contestant.</p>
      </div>
      <div class="panel chart-panel">${body}</div>
    </section>
  `;
}

/* ---------- chart drawing ---------- */

function buildChartSeries(state) {
  const episodes = [...state.series].sort((a, b) => num(a.number) - num(b.number) || num(a.episodeId) - num(b.episodeId));
  const series = state.people.map((person, index) => ({
    person,
    color: PALETTE[index % PALETTE.length],
    dash: index < PALETTE.length ? '' : DASHES[(Math.floor(index / PALETTE.length) - 1) % DASHES.length],
    values: episodes.map((episode) => num(episode.points ? episode.points[String(person.id)] : 0))
  }));
  return { episodes, series };
}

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

  const { episodes, series } = buildChartSeries(state);
  if (!episodes.length || !series.length) return;

  const visible = series.filter((entry) => !chartState.hidden.has(entry.person.id));
  const margin = { top: 16, right: 16, bottom: 30, left: width < 360 ? 32 : 42 };
  const plotW = Math.max(40, width - margin.left - margin.right);
  const plotH = Math.max(40, height - margin.top - margin.bottom);

  let min = 0;
  let max = 0;
  for (const entry of series) {
    for (const value of entry.values) {
      if (value < min) min = value;
      if (value > max) max = value;
    }
  }
  if (min === max) max = min + 1;

  const domain = niceTicks(min, max);
  const { lo, hi } = domain;

  const x = (index) => episodes.length === 1
    ? margin.left + plotW / 2
    : margin.left + (index / (episodes.length - 1)) * plotW;
  const y = (value) => margin.top + ((hi - value) / (hi - lo)) * plotH;
  const baseline = margin.top + plotH;

  const parts = [];
  parts.push(`<svg viewBox="0 0 ${width} ${height}" width="100%" height="100%" role="presentation" focusable="false">`);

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
  for (const index of labelIndices) {
    parts.push(`<text class="axis-text" x="${x(index).toFixed(1)}" y="${height - 10}" text-anchor="middle">E${esc(episodes[index].number)}</text>`);
  }

  for (const entry of visible) {
    const path = entry.values.map((value, index) =>
      `${index === 0 ? 'M' : 'L'}${x(index).toFixed(1)},${y(value).toFixed(1)}`
    ).join(' ');
    const dashAttr = entry.dash ? ` stroke-dasharray="${entry.dash}"` : '';
    parts.push(`<path class="series-line" data-person="${entry.person.id}" d="${path}" fill="none" stroke="${entry.color}" stroke-width="2.25" stroke-linecap="round" stroke-linejoin="round"${dashAttr}></path>`);
  }

  if (episodes.length === 1) {
    for (const entry of visible) {
      parts.push(`<circle cx="${x(0).toFixed(1)}" cy="${y(entry.values[0]).toFixed(1)}" r="5" fill="${entry.color}" stroke="#0b0b0b" stroke-width="2"></circle>`);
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
    series: visible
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

function initChart(state) {
  const wrap = document.getElementById('chart-wrap');
  const legend = document.getElementById('chart-legend');
  if (!wrap || !legend) return false;

  chartState.wrap = wrap;
  chartState.geo = null;
  chartState.activeIndex = null;

  const validIds = new Set(state.people.map((person) => person.id));
  for (const id of [...chartState.hidden]) {
    if (!validIds.has(id)) chartState.hidden.delete(id);
  }

  legend.innerHTML = renderLegendItems(state);
  updateLegendPressed(state);

  legend.addEventListener('click', (event) => {
    const button = event.target.closest('.legend-item');
    if (button) {
      const id = Number(button.dataset.person);
      if (chartState.hidden.has(id)) chartState.hidden.delete(id);
      else chartState.hidden.add(id);
      updateLegendPressed(state);
      updateChartNote(state);
      drawChart(state);
      return;
    }
    if (event.target.closest('#legend-reset')) {
      chartState.hidden.clear();
      updateLegendPressed(state);
      updateChartNote(state);
      drawChart(state);
      const first = legend.querySelector('.legend-item');
      if (first) first.focus();
    }
  });

  const setHighlight = (personId) => {
    const active = personId != null;
    wrap.classList.toggle('is-highlighting', active);
    wrap.querySelectorAll('.series-line').forEach((line) => {
      line.classList.toggle('is-highlighted', active && Number(line.dataset.person) === personId);
    });
  };

  const onLegendHover = (event) => {
    const item = event.target.closest('.legend-item');
    if (!item) return;
    if (event.type === 'pointerout' && item.contains(event.relatedTarget)) return;
    setHighlight(event.type === 'pointerover' ? Number(item.dataset.person) : null);
  };
  legend.addEventListener('pointerover', onLegendHover);
  legend.addEventListener('pointerout', onLegendHover);

  const onLegendFocus = (event) => {
    const item = event.target.closest('.legend-item');
    if (!item) return;
    if (event.type === 'focusout' && item.contains(event.relatedTarget)) return;
    setHighlight(event.type === 'focusin' ? Number(item.dataset.person) : null);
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
  return true;
}

function updateLegendPressed(state) {
  const legend = document.getElementById('chart-legend');
  if (!legend) return;

  legend.querySelectorAll('.legend-item').forEach((button) => {
    const id = Number(button.dataset.person);
    button.setAttribute('aria-pressed', chartState.hidden.has(id) ? 'false' : 'true');
  });

  const reset = document.getElementById('legend-reset');
  if (reset) reset.hidden = chartState.hidden.size === 0;

  const note = document.getElementById('chart-note');
  if (note && chartState.hidden.size >= state.people.length && state.people.length > 0) {
    note.textContent = 'All lines are hidden. Choose a name in the legend to bring one back.';
    note.hidden = false;
  }
}

function updateChartNote(state) {
  const note = document.getElementById('chart-note');
  if (!note) return;

  if (!state.people.length) {
    note.hidden = true;
    return;
  }

  if (chartState.hidden.size >= state.people.length) {
    note.textContent = 'All lines are hidden. Choose a name in the legend to bring one back.';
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
  if (hoverLayer && hoverLine && hoverDots) {
    hoverLayer.style.display = '';
    hoverLine.setAttribute('x1', xPos.toFixed(1));
    hoverLine.setAttribute('x2', xPos.toFixed(1));
    hoverDots.innerHTML = series.map((entry) => (
      `<circle cx="${xPos.toFixed(1)}" cy="${geo.y(entry.values[index]).toFixed(1)}" r="3.4" fill="${entry.color}" stroke="#0b0b0b" stroke-width="1.5"></circle>`
    )).join('');
  }

  const tip = wrap.querySelector('.chart-tip');
  if (!tip) return;

  const rows = series.map((entry) => ({
    name: entry.person.name || 'Unnamed',
    value: entry.values[index],
    color: entry.color
  })).sort((a, b) => b.value - a.value || a.name.localeCompare(b.name));

  const dense = rows.length > 6;
  tip.innerHTML = `
    <div class="chart-tip__title">E${esc(episode.number)}${episode.name ? ` — ${esc(episode.name)}` : ''}</div>
    <div class="chart-tip__list${dense ? ' chart-tip__list--dense' : ''}">
      ${rows.map((row) => `
        <div class="chart-tip__row">
          <span class="chart-tip__name">
            <span class="legend-swatch" style="background:${row.color}" aria-hidden="true"></span>
            <span>${esc(row.name)}</span>
          </span>
          <span class="chart-tip__val${row.value < 0 ? ' is-neg' : ''}">${formatPoints(row.value)}</span>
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
  const sectionNumber = state.teams.length ? '04' : '03';

  if (!episodes.length) {
    return `
      <section class="section section--episodes" aria-labelledby="breakdown-title">
        <div class="section-head">
          <div>
            <p class="eyebrow">${sectionNumber} · Episode by episode</p>
            <h2 id="breakdown-title">Episode breakdown</h2>
          </div>
        </div>
        <div class="panel empty-inline">
          <strong>No episodes yet.</strong> Create one in the <a href="/admin">admin console</a> to see the per-task scores here.
        </div>
      </section>
    `;
  }

  const selected = pageState.selectedEpisodeId;
  const options = episodes.map((episode) => (
    `<option value="${episode.id}"${episode.id === selected ? ' selected' : ''}>E${esc(episode.number)}${episode.name ? ` — ${esc(episode.name)}` : ''}</option>`
  )).join('');

  return `
    <section class="section section--episodes" aria-labelledby="breakdown-title">
      <div class="section-head">
        <div>
          <p class="eyebrow">${sectionNumber} · Episode by episode</p>
          <h2 id="breakdown-title">Episode breakdown</h2>
        </div>
        <p class="section-note">Raw scores per task. Team scores sit on their own row and count towards each member’s series total.</p>
      </div>
      <div class="panel" id="episode-panel">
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
        </div>
        <div id="episode-body"></div>
      </div>
    </section>
  `;
}

function bindBreakdown() {
  const select = document.getElementById('episode-select');
  if (!select) return;

  select.addEventListener('change', () => {
    pageState.selectedEpisodeId = Number(select.value);
    renderBreakdown(pageState.data);
  });

  const previous = document.getElementById('ep-prev');
  const next = document.getElementById('ep-next');
  const step = (delta) => {
    const episodes = sortedEpisodes(pageState.data);
    const index = episodes.findIndex((episode) => episode.id === pageState.selectedEpisodeId);
    const target = episodes[index + delta];
    if (target) {
      pageState.selectedEpisodeId = target.id;
      renderBreakdown(pageState.data);
    }
  };

  if (previous) previous.addEventListener('click', () => step(-1));
  if (next) next.addEventListener('click', () => step(1));
}

function renderBreakdown(state) {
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

  body.innerHTML = renderScoreTable(state, episode, scores);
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

    if (score.personId != null) {
      type = 'person';
      id = score.personId;
      const person = personById.get(id);
      name = person && person.name ? person.name : 'Unknown contestant';
      color = colorFor(state, id);
    } else if (score.teamId != null) {
      type = 'team';
      id = score.teamId;
      const team = teamById.get(id);
      name = team && team.name ? team.name : 'Unknown team';
    } else {
      continue;
    }

    const key = rowKey(type, id);
    let row = rows.get(key);
    if (!row) {
      row = { key, type, name, color, cells: new Map(), total: 0 };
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

    return `<tr>
      <th scope="row">
        <span class="subject-cell">
          ${row.type === 'person'
            ? `<span class="avatar" style="--avatar-color:${row.color}" aria-hidden="true">${esc(initials(row.name))}</span>`
            : `<span class="avatar avatar--team" style="--avatar-color:#ff5b66" aria-hidden="true">${esc(initials(row.name))}</span>`}
          <span title="${esc(row.name)}">${esc(row.name)}</span>
          ${row.type === 'team' ? '<span class="tag-team">Team</span>' : ''}
        </span>
      </th>
      ${cells}
      <td class="row-total${row.total < 0 ? ' is-neg' : ''}">${formatPoints(row.total)}</td>
    </tr>`;
  };

  const peopleHtml = peopleRows.map(renderRow).join('');
  const teamHtml = teamRows.map(renderRow).join('');
  const teamGroup = teamRows.length
    ? `<tr class="team-group"><th scope="colgroup" colspan="${columns.length + 2}">Teams</th></tr>${teamHtml}`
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
            <th scope="col">Contestant</th>
            ${headCells}
            <th scope="col">Total</th>
          </tr>
        </thead>
        <tbody>
          ${peopleHtml}
          ${teamGroup}
        </tbody>
      </table>
    </div>
    <p class="table-hint">Swipe the table sideways to see every task.</p>
    <ul class="task-key" aria-label="Task key">${keyItems}</ul>
  `;
}

/* ---------- loading ---------- */

async function loadState() {
  const dashboard = document.getElementById('dashboard');
  if (!dashboard) return;

  try {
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
      const message = payload && payload.error ? payload.error : `The server answered with ${response.status}.`;
      throw new Error(message);
    }

    pageState.data = normalizeState(payload);
    render();
  } catch (error) {
    const message = error instanceof TypeError
      ? 'Could not reach the server. Check your connection and try again.'
      : (error && error.message ? error.message : 'The scoreboard could not be loaded.');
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

loadState();
loadVersion();
