// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { flush } from 'solid-js';
import { render } from '@solidjs/web';
import type { Handle, ServiceCard, User } from '@workfort/sharkfin-client';
import { Message } from '../../src/components/message';
import { cardPings, safeCardUrl } from '../../src/lib/service-card';

const USERS = new Set(['kaz', 'adjutant', 'adjutant-lead', 'sam']);
const HANDLES = new Map<string, Handle>([
  ['adjutant', { slug: 'adjutant', mode: 'exclusive', holder: 'adjutant-lead' }],
  ['team', { slug: 'team', mode: 'broadcast', members: ['kaz', 'sam'] }],
]);

function show(serviceCard: ServiceCard, extra: Partial<Parameters<typeof Message>[0]> = {}) {
  const el = document.createElement('div');
  render(
    () => (
      <Message
        channel="general"
        messageId={7}
        from="service-example"
        fromType="service"
        body="plain text with `a command`"
        sentAt="2027-01-01T12:00:00Z"
        knownUsers={USERS}
        usersByName={new Map<string, User>()}
        handlesBySlug={HANDLES}
        currentUsername="kaz"
        serviceCard={serviceCard}
        {...extra}
      />
    ),
    el,
  );
  return el;
}

const text = (el: Element, sel: string) => el.querySelector(sel)?.textContent;

describe('service card', () => {
  it('draws a full card in place of the body', () => {
    const el = show({
      layout: 'full', tone: 'danger', icon: 'x_circle', title: 'Checks failed', subtitle: 'Compute · wi_1',
      summary: 'Move shared storage', detail: 'No answer.', notice: { tone: 'warning', icon: 'alert_triangle', text: 'Changes tests' },
      action: { label: 'Open run', url: 'https://example.com/run' },
    });
    expect(text(el, '.sf-service-card__title')).toBe('Checks failed');
    expect(text(el, '.sf-service-card__subtitle')).toBe('Compute · wi_1');
    expect(text(el, '.sf-service-card__summary')).toBe('Move shared storage');
    expect(text(el, '.sf-service-card__notice')).toBe('Changes tests');
    expect(el.querySelector('.sf-service-badge')?.getAttribute('data-tone')).toBe('danger');
    expect(el.querySelector('.sf-service-badge svg')?.getAttribute('data-icon')).toBe('x_circle');
    const link = el.querySelector<HTMLAnchorElement>('void-button.sf-service-card__action > a')!;
    expect(link.textContent).toBe('Open run');
    expect(link.target).toBe('_blank');
    expect(link.rel).toBe('noopener noreferrer');
    expect(el.textContent).not.toContain('a command');
    expect(el.querySelector('.sf-msg')?.classList.contains('sf-msg--bot')).toBe(false);
  });

  it('shows 3 rows and the number of the others, as a link to the action', () => {
    const items = Array.from({ length: 10 }, (_, i) => ({ label: `check ${i}`, actionLabel: 'See the log', url: `https://example.com/${i}` }));
    const el = show({ layout: 'full', title: 'x', items, action: { label: 'Open run', url: '/runs/7' } });
    const rows = [...el.querySelectorAll('.sf-service-card__row')];
    expect(rows).toHaveLength(4);
    expect(rows[3]!.textContent).toBe('7 more');
    expect(rows[3]!.querySelector('a')?.getAttribute('href')).toBe('/runs/7');

    const counted = show({ layout: 'full', title: 'x', items: items.slice(0, 3), itemsOverflowCount: 4 });
    expect([...counted.querySelectorAll('.sf-service-card__row')].at(-1)!.textContent).toBe('4 more');
  });

  it('opens the other rows in place when there is no link', () => {
    const el = show({ layout: 'full', title: 'x', items: ['a', 'b', 'c', 'd', 'e'].map((label) => ({ label })), itemsOverflowCount: 2 });
    const more = el.querySelector<HTMLButtonElement>('.sf-service-card__row button')!;
    expect(more.textContent).toBe('4 more');
    more.click();
    flush();
    expect([...el.querySelectorAll('.sf-service-card__row')].map((r) => r.textContent)).toEqual(['a', 'b', 'c', 'd', 'e', '2 more']);
  });

  it('makes the whole slim line the link, and only with an address', () => {
    const el = show({ layout: 'slim', title: 'Merged: x', contextLabel: 'Compute', action: { url: '/flow/items/wi_1' } });
    expect(el.querySelector('a.sf-service-slim')?.getAttribute('href')).toBe('/flow/items/wi_1');
    expect(text(el, '.sf-service-slim__context')).toBe('Compute');
    expect(show({ layout: 'slim', title: 'Paused' }).querySelector('a')).toBeNull();
  });

  it('draws the comment as Markdown with mention chips, and no HTML', () => {
    const el = show(
      {
        layout: 'comment', subtitle: 'Example', actor: { username: 'sam', verb: 'commented' }, refLabel: 'wi_1',
        markdown: '@kaz (cc @adjutant) **Bold**\n\n- one\n- two\n\n@all <img src=x onerror=alert(1)> [x](javascript:alert(1))',
      },
      { mentions: ['kaz'], mentionsExplicit: true },
    );
    expect(text(el, '.sf-service-card__title')).toBe('sam commented');
    expect(el.querySelectorAll('.sf-msg__text li')).toHaveLength(2);
    expect(text(el, '.sf-msg__text strong')).toBe('Bold');
    const chips = [...el.querySelectorAll('.sf-mention')];
    expect(chips.map((c) => c.textContent)).toEqual(['@kaz', '@adjutant']); // @all calls nobody
    expect(chips.map((c) => c.classList.contains('sf-mention--self'))).toEqual([true, false]);
    expect(el.querySelector('img, script')).toBeNull();
    expect(el.querySelector('a[href^="javascript"]')).toBeNull();
    expect(el.textContent).toContain('<img src=x');
  });

  it('does not show the reader as called when only the card names them', () => {
    const el = show({ layout: 'comment', actor: { username: 'sam' }, markdown: '@kaz hello' });
    expect(el.querySelector('.sf-mention--self')).toBeNull();
  });

  it('keeps all other texts as text, and drops unsafe links', () => {
    const evil = '<b>x</b> **y** @all';
    const el = show({
      layout: 'full', title: evil, subtitle: evil, summary: evil, detail: evil, notice: { text: evil },
      items: [{ label: evil, actionLabel: 'Log', url: 'javascript:alert(1)' }],
      action: { label: 'Open', url: '//evil.example' },
    });
    expect(el.querySelector('b, strong, .sf-service-card a, .sf-service-card .sf-mention')).toBeNull();
    for (const sel of ['title', 'subtitle', 'summary', 'muted', 'notice', 'row-label']) expect(text(el, `.sf-service-card__${sel}`)).toBe(evil);
  });

  it('puts who it calls above the card, unless the card names them', () => {
    const el = show({ layout: 'full', title: 'x' }, { body: '@adjutant ready', mentions: ['adjutant-lead'], mentionsExplicit: true });
    expect([...el.querySelectorAll('.sf-service-pings .sf-mention')].map((c) => c.textContent)).toEqual(['@adjutant']);
    const named = show({ layout: 'comment', actor: { username: 'sam' }, markdown: 'cc @adjutant' }, { body: 'x', mentions: ['adjutant-lead'] });
    expect(named.querySelector('.sf-service-pings')).toBeNull();
  });

  it("is headed by the service's display name, like its plain messages", () => {
    const sender = { username: 'service-example', displayName: 'Example', online: true, type: 'service' };
    expect(text(show({ layout: 'slim', title: 'x' }, { sender }), '.sf-msg__author')).toBe('Example');
    expect(text(show({ layout: 'slim', title: 'x' }, { sender, serviceCard: undefined }), '.sf-msg__author')).toBe('Example');
    expect(text(show({ layout: 'slim', title: 'x' }, { sender, fromType: 'user' }), '.sf-msg__author')).toBe('service-example');
  });

  it('has the usual reactions, below the card', () => {
    const el = show({ layout: 'slim', title: 'x' }, { reactions: [{ emoji: '👍', count: 1, users: ['sam'] }], canReact: true, onToggleReaction: vi.fn() });
    const bar = el.querySelector('.sf-msg__reactions')!;
    expect(el.querySelector('.sf-service-card-box')!.compareDocumentPosition(bar) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('wins over what the body or the metadata would draw', () => {
    const el = show({ layout: 'slim', title: 'x' }, { body: '[FIRING:1] Disk', metadata: { command_card: { version: 1, command: 'q', kind: 'markdown' } } });
    expect(el.querySelector('.sf-msg__alert, .sf-command-card')).toBeNull();
    expect(text(el, '.sf-msg__author')).toBe('service-example');
  });
});

describe('cardPings', () => {
  it('names a handle or group as the body does, once', () => {
    expect(cardPings(['adjutant-lead', 'kaz', 'sam'], undefined, '@adjutant and @team: `@sam`', HANDLES)).toEqual(['adjutant', 'team']);
    expect(cardPings(['kaz'], undefined, 'no names', HANDLES)).toEqual(['kaz']);
    expect(cardPings(['kaz', 'sam'], 'see `@kaz`, @sam', '@kaz @sam', HANDLES)).toEqual(['kaz']);
    expect(cardPings(undefined, 'x', '@kaz')).toEqual([]);
  });
});

describe('safeCardUrl', () => {
  it('takes https and Fort paths only', () => {
    for (const ok of ['https://example.com/x?y#z', '/flow/items/wi_1']) expect(safeCardUrl(ok)).toBe(ok);
    for (const bad of ['http://x.y', 'javascript:alert(1)', 'data:x', '//x.y', '/\\x.y', '/\t/x.y', 'x', '', 'https://a@b.c', 'https:x.y', null]) {
      expect(safeCardUrl(bad)).toBeNull();
    }
  });
});
