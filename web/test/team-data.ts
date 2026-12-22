// Generated data at the size every WorkFort list has to work with: 1,200 users and agents, 100 teams, 700+ channels.
import type { Channel, ChannelTeam, UnreadCount, User } from '@workfort/sharkfin-client';

const TEAM_WORDS = ['atlas', 'beacon', 'cobalt', 'delta', 'ember', 'fjord', 'granite', 'harbor', 'iris', 'juniper', 'kestrel', 'lumen', 'meridian', 'nimbus', 'onyx', 'pioneer', 'quartz', 'raven', 'sierra', 'tundra'];
const CHANNEL_WORDS = ['general', 'dev', 'design', 'ops', 'releases', 'support', 'qa', 'research'];
export const OWN_TEAMS = 17;
export const NO_TEAM_CHANNELS = ['announcements', 'everyone', 'human-needed', 'water-cooler'];

export interface TeamData {
  users: User[];
  teams: ChannelTeam[];
  /** The first 17 teams. */
  myTeams: ChannelTeam[];
  channels: Channel[];
}

/**
 * Teams "Atlas 1" to "Tundra 5", handles `atlas-1` and so on. Each has a general channel, four more, and two
 * sub-channels of its dev channel. The person is in the first 17 teams, there in every channel but the last two.
 * The first team has 40 more channels they have not joined.
 */
export function teamData(): TeamData {
  const users = Array.from({ length: 1200 }, (_, i) => ({
    username: i % 3 === 0 ? `bot-${i}` : `person-${i}`,
    online: i % 2 === 0,
    type: i % 3 === 0 ? 'agent' : 'user',
  })) as User[];
  const teams = Array.from({ length: 100 }, (_, i) => {
    const word = TEAM_WORDS[i % 20];
    const n = Math.floor(i / 20) + 1;
    return { id: `tm_${String(i).padStart(3, '0')}`, slug: `${word}-${n}`, name: `${word[0].toUpperCase()}${word.slice(1)} ${n}` };
  });
  const channels: Channel[] = [];
  const add = (name: string, member: boolean, team?: ChannelTeam, parentName?: string) =>
    channels.push({ uuid: `uuid-${name}`, name, public: true, member, ...(team && { team }), ...(parentName && { parentName }) });
  teams.forEach((team, t) => {
    const own = t < OWN_TEAMS;
    for (let c = 0; c < 5; c++) add(`${team.slug}-${CHANNEL_WORDS[c]}`, own && c < 3, team);
    for (const sub of ['nightly', 'triage']) add(`${team.slug}-dev-${sub}`, own, team, `${team.slug}-dev`);
    if (t === 0) for (let i = 1; i <= 40; i++) add(`${team.slug}-topic-${String(i).padStart(2, '0')}`, false, team);
  });
  for (const name of NO_TEAM_CHANNELS) add(name, true);
  return { users, teams, myTeams: teams.slice(0, OWN_TEAMS), channels };
}

export const unread = (channel: string, unreadCount: number, mentionCount = 0): UnreadCount => ({
  channel,
  type: 'channel',
  unreadCount,
  mentionCount,
});
