// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
import { compactActionsFallbackHeight, computeCompactActionsPlacement, Message } from '../../src/components/message';
import {
  formatFullTimestamp,
  formatLocalizedTimestamp,
  formatTime,
  formatTimestampTooltip,
  syncHostHourCycle,
} from '../../src/lib/date';
import { resetTtsForTests } from '../../src/lib/tts';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  render(component, container);
  return container;
}

describe('Message', () => {
  it('renders author, time with full-timestamp tooltip, and body', () => {
    const sentAt = '2026-03-15T09:14:27Z';
    const el = renderInto(() => (
      <Message from="alice" body="hello world" sentAt={sentAt} />
    ));
    expect(el.querySelector('.sf-msg__author')?.textContent).toBe('alice');
    expect(el.querySelector('.sf-msg__text')?.textContent).toBe('hello world');
    expect(el.querySelector('.sf-msg__gutter void-avatar')).toBeTruthy();

    const headerTime = el.querySelector('.sf-msg__header time.sf-msg__time');
    expect(headerTime?.textContent).toBe(formatTime(sentAt));
    expect(headerTime?.getAttribute('datetime')).toBe(sentAt);

    const tooltip = el.querySelector('.sf-msg__header void-tooltip.sf-msg__time-tooltip');
    expect(tooltip?.querySelector('void-tooltip-trigger time.sf-msg__time')).toBe(headerTime);
    expect(tooltip?.querySelector('void-tooltip-content')?.textContent).toBe(formatFullTimestamp(sentAt));
  });

  it('renders void-avatar initials from username', () => {
    const el = renderInto(() => (
      <Message from="alice-chen" body="hi" sentAt="2026-03-15T09:14:00Z" />
    ));
    const avatar = el.querySelector('.sf-msg__avatar') as any;
    expect(avatar?.tagName.toLowerCase()).toBe('void-avatar');
    expect(avatar?.initials ?? avatar?.getAttribute('initials')).toBe('AC');
    expect(avatar?.alt ?? avatar?.getAttribute('alt')).toBe('alice-chen');
  });

  it('shows badge for agent/service/bot but hides for user and OIDC id-token', () => {
    const agentEl = renderInto(() => (
      <Message from="helper" fromType="agent" body="ready" sentAt="2026-03-15T09:14:00Z" />
    ));
    expect(agentEl.querySelector('void-badge')?.textContent).toBe('agent');

    const oidcEl = renderInto(() => (
      <Message from="kazw" fromType="id-token" body="hi" sentAt="2026-03-15T09:14:00Z" />
    ));
    expect(oidcEl.querySelector('void-badge')).toBeFalsy();

    const userEl = renderInto(() => (
      <Message from="alice" fromType="user" body="hi" sentAt="2026-03-15T09:14:00Z" />
    ));
    expect(userEl.querySelector('void-badge')).toBeFalsy();
  });

  it('shows service and bot senders as an orange outlined bot pill with the bot style', () => {
    for (const fromType of ['service', 'bot']) {
      const el = renderInto(() => (
        <Message from="service-flow" fromType={fromType} body="done" sentAt="2026-03-15T09:14:00Z" />
      ));
      const badge = el.querySelector('void-badge') as any;
      expect(badge?.textContent).toBe('bot');
      expect(badge?.variant ?? badge?.getAttribute('variant')).toBe('outline');
      expect(badge?.color ?? badge?.getAttribute('color')).toBe('warning');
      expect(el.querySelector('.sf-msg--bot')).toBeTruthy();
    }
    for (const fromType of ['agent', 'user']) {
      const el = renderInto(() => (
        <Message from="helper" fromType={fromType} body="done" sentAt="2026-03-15T09:14:00Z" />
      ));
      const badge = el.querySelector('void-badge') as any;
      if (fromType === 'agent') {
        expect(badge?.variant ?? badge?.getAttribute('variant')).toBe('outline');
        expect(badge?.color ?? badge?.getAttribute('color')).toBe('info');
      }
      expect(el.querySelector('.sf-msg--bot')).toBeFalsy();
    }
  });

  it('keeps the mention style and the bot pill when a bot mentions you', () => {
    const el = renderInto(() => (
      <Message
        from="service-flow"
        fromType="service"
        body="@kazw review this"
        sentAt="2026-03-15T09:14:00Z"
        mentions={['kazw']}
        currentUsername="kazw"
      />
    ));
    expect(el.querySelector('.sf-msg--mentioned')).toBeTruthy();
    expect(el.querySelector('.sf-msg--bot')).toBeFalsy();
    expect(el.querySelector('void-badge')?.textContent).toBe('bot');
  });

  it('renders FIRING and RESOLVED badges for alertmanager messages', () => {
    const firingEl = renderInto(() => (
      <Message
        from="alertmanager"
        fromType="service"
        body={'[FIRING:2] DiskFull (critical)\n- /var full (host=db-1)'}
        sentAt="2026-03-15T09:14:00Z"
      />
    ));
    const firingBadges = firingEl.querySelectorAll('.sf-msg__alert void-badge');
    expect(firingBadges.length).toBe(1);
    expect(firingBadges[0].textContent).toBe('FIRING:2');
    expect((firingBadges[0] as any).color ?? firingBadges[0].getAttribute('color')).toBe('error');
    expect(firingEl.querySelector('.sf-msg__alert-title')?.textContent).toBe('DiskFull (critical)');
    const alertDetails = firingEl.querySelector('void-prose.sf-msg__alert-details') as HTMLElement;
    expect(alertDetails).toBeTruthy();
    expect(alertDetails.hasAttribute('preserve')).toBe(true);
    expect(alertDetails.hasAttribute('compact')).toBe(true);
    expect(alertDetails.getAttribute('width')).toBe('full');
    expect(alertDetails.textContent).toBe('- /var full (host=db-1)');

    const resolvedEl = renderInto(() => (
      <Message
        from="alertmanager"
        fromType="service"
        body="[RESOLVED] DiskFull"
        sentAt="2026-03-15T09:15:00Z"
      />
    ));
    const resolvedBadge = resolvedEl.querySelector('.sf-msg__alert void-badge') as any;
    expect(resolvedBadge?.textContent).toBe('RESOLVED');
    expect(resolvedBadge?.color ?? resolvedBadge?.getAttribute('color')).toBe('success');
  });

  it('renders faint gutter timestamp with tooltip instead of avatar and header for continuation messages', () => {
    const sentAt = '2026-03-15T09:14:42Z';
    const el = renderInto(() => (
      <Message from="alice" body="continued" sentAt={sentAt} continuation />
    ));
    expect(el.querySelector('.sf-msg--cont')).toBeTruthy();
    expect(el.querySelector('void-avatar')).toBeFalsy();
    expect(el.querySelector('.sf-msg__header')).toBeFalsy();

    const gutterTime = el.querySelector('.sf-msg__gutter time.sf-msg__time.sf-msg__time--gutter');
    expect(gutterTime?.textContent).toBe(formatTime(sentAt));
    expect(gutterTime?.getAttribute('datetime')).toBe(sentAt);

    const tooltip = el.querySelector('.sf-msg__gutter void-tooltip.sf-msg__time-tooltip');
    expect(tooltip?.querySelector('void-tooltip-trigger time.sf-msg__time--gutter')).toBe(gutterTime);
    expect(tooltip?.querySelector('void-tooltip-content')?.textContent).toBe(formatFullTimestamp(sentAt));
  });

  it('highlights @mentions and navigable #channel references', () => {
    const onSelectChannel = vi.fn();
    const el = renderInto(() => (
      <Message
        from="bob"
        body="Hey @alice please check #general"
        sentAt="2026-03-15T09:14:00Z"
        knownUsers={new Set(['alice'])}
        knownChannels={new Set(['general'])}
        onSelectChannel={onSelectChannel}
      />
    ));
    const mention = el.querySelector('.sf-mention');
    expect(mention?.textContent).toBe('@alice');

    const chBtn = el.querySelector('button.sf-channel-ref--link') as HTMLButtonElement;
    expect(chBtn).toBeTruthy();
    expect(chBtn.textContent).toBe('#general');
    chBtn.click();
    expect(onSelectChannel).toHaveBeenCalledWith('general');
  });

  it('renders an alias #old-name link like any channel link, titled with and navigating to the canonical name', () => {
    const onSelectChannel = vi.fn();
    const onNavigateDeepLink = vi.fn();
    const el = renderInto(() => (
      <Message
        from="alice"
        body="see #agent-sharkfin, #agent-sharkfin#42 and #general"
        sentAt="2026-03-15T09:14:00Z"
        knownChannels={new Set(['sharkfin', 'general'])}
        channelAliases={new Map([['agent-sharkfin', 'sharkfin']])}
        onSelectChannel={onSelectChannel}
        onNavigateDeepLink={onNavigateDeepLink}
      />
    ));
    const btns = [...el.querySelectorAll('button.sf-channel-ref.sf-channel-ref--link')] as HTMLButtonElement[];
    expect(btns.map((b) => b.textContent)).toEqual(['#agent-sharkfin', '#agent-sharkfin#42', '#general']);
    expect(btns.map((b) => b.getAttribute('type'))).toEqual(['button', 'button', 'button']);
    expect(btns.map((b) => b.className)).toEqual([
      'sf-channel-ref sf-channel-ref--link',
      'sf-channel-ref sf-channel-ref--link',
      'sf-channel-ref sf-channel-ref--link',
    ]);
    expect(btns[0].getAttribute('title')).toBe('Renamed to #sharkfin');
    expect(btns[1].getAttribute('title')).toBe('Renamed to #sharkfin');
    expect(btns[2].hasAttribute('title')).toBe(false);
    btns[0].click();
    expect(onSelectChannel).toHaveBeenCalledWith('sharkfin');
    btns[1].click();
    expect(onNavigateDeepLink).toHaveBeenCalledWith({ channel: 'sharkfin', seq: 42 });
  });

  it('renders GFM markdown while preserving mentions/channels outside code and leaving code literal', () => {
    const onSelectChannel = vi.fn();
    const el = renderInto(() => (
      <Message
        from="alice"
        body={'- Ping **@bob** in #sharkfin\n\nCheck `@bob #sharkfin`\n```sh\necho @bob #sharkfin\n```'}
        sentAt="2026-03-15T09:14:00Z"
        knownUsers={new Set(['bob'])}
        knownChannels={new Set(['sharkfin'])}
        onSelectChannel={onSelectChannel}
      />
    ));

    expect(el.querySelector('void-prose ul')).toBeTruthy();
    const strongMention = el.querySelector('strong .sf-mention');
    expect(strongMention?.textContent).toBe('@bob');
    expect(el.querySelectorAll('.sf-mention').length).toBe(1);
    expect(el.querySelectorAll('.sf-channel-ref').length).toBe(1);
    expect(el.querySelector('void-prose code')?.textContent).toBe('@bob #sharkfin');
    expect(el.querySelector('void-card.void-code-block pre code')?.textContent).toBe('echo @bob #sharkfin');

    const chBtn = el.querySelector('button.sf-channel-ref--link') as HTMLButtonElement;
    chBtn.click();
    expect(onSelectChannel).toHaveBeenCalledWith('sharkfin');
  });

  it('highlights messages mentioning currentUsername and marks @self pills', () => {
    const selfEl = renderInto(() => (
      <Message
        from="alice"
        body="Hey @kazw check with @bob"
        sentAt="2026-03-15T09:14:00Z"
        mentions={['kazw', 'bob']}
        currentUsername="kazw"
        knownUsers={new Set(['kazw', 'bob'])}
      />
    ));
    expect(selfEl.querySelector('.sf-msg--mentioned')).toBeTruthy();
    expect(selfEl.querySelector('.sf-mention--self')?.textContent).toBe('@kazw');
    expect(selfEl.querySelectorAll('.sf-mention--self').length).toBe(1);

    const otherEl = renderInto(() => (
      <Message
        from="alice"
        body="Hey @bob"
        sentAt="2026-03-15T09:14:00Z"
        mentions={['bob']}
        currentUsername="kazw"
        knownUsers={new Set(['kazw', 'bob'])}
      />
    ));
    expect(otherEl.querySelector('.sf-msg--mentioned')).toBeFalsy();
    expect(otherEl.querySelector('.sf-mention--self')).toBeFalsy();
  });

  it('updates @self highlighting when currentUsername resolves after render', () => {
    const [me, setMe] = createSignal('');
    const el = renderInto(() => (
      <Message
        from="alice"
        body="Hey @kazw check with @bob"
        sentAt="2026-03-15T09:14:00Z"
        mentions={['kazw', 'bob']}
        currentUsername={me()}
        knownUsers={new Set(['kazw', 'bob'])}
      />
    ));
    expect(el.querySelector('.sf-mention--self')).toBeFalsy();
    expect(el.querySelector('.sf-msg--mentioned')).toBeFalsy();

    setMe('kazw');
    flush();
    expect(el.querySelector('.sf-mention--self')?.textContent).toBe('@kazw');
    expect(el.querySelector('.sf-msg--mentioned')).toBeTruthy();
  });

  it('renders @all as self-highlighted mention pill while leaving inline `@all` literal', () => {
    const el = renderInto(() => (
      <Message
        from="alice"
        body="Attention @all — compare with `@all` code"
        sentAt="2026-03-15T09:14:00Z"
        mentions={['kazw']}
        currentUsername="kazw"
        knownUsers={new Set(['alice', 'kazw'])}
      />
    ));
    expect(el.querySelector('.sf-msg--mentioned')).toBeTruthy();
    const selfPills = el.querySelectorAll('.sf-mention.sf-mention--self');
    expect(selfPills).toHaveLength(1);
    expect(selfPills[0].textContent).toBe('@all');
    expect(el.querySelector('void-prose code')?.textContent).toBe('@all');
  });

  it('copies raw text and exposes Reply dropdown for inserting reference or copying permalink', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    const onInsertReference = vi.fn();
    const origClipboard = navigator.clipboard;
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });
    try {
      const el = renderInto(() => (
        <Message
          channel="sharkfin"
          messageId={42}
          from="alice"
          body="copy me please"
          sentAt="2026-03-15T09:14:00Z"
          onInsertReference={onInsertReference}
        />
      ));
      const copyBtn = el.querySelector('void-button[aria-label="Copy message text"]') as HTMLElement;
      const replyBtn = el.querySelector('void-button[aria-label="Reply options"]') as HTMLElement;
      const replyPopover = el.querySelector('void-popover.sf-msg__reply-popover') as HTMLElement;
      expect(copyBtn).toBeTruthy();
      expect(replyBtn).toBeTruthy();
      expect(replyPopover).toBeTruthy();
      // The chevron is a drawn icon, not a font glyph that a phone may lack.
      expect(replyBtn.textContent?.trim()).toBe('Reply');
      expect(replyBtn.querySelector('svg.sf-msg__chevron[aria-hidden="true"]')).toBeTruthy();

      copyBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(writeText).toHaveBeenCalledWith('copy me please');
      expect(copyBtn.textContent?.trim()).toBe('Copied');

      // Lazy menu mounts when popover opens; Put in message inserts #channel#id.
      expect(replyPopover.querySelector('void-menu')).toBeFalsy();
      replyPopover.dispatchEvent(new CustomEvent('void-open', { bubbles: true }));
      const menu = replyPopover.querySelector('void-menu.sf-msg__reply-menu') as HTMLElement;
      expect(menu).toBeTruthy();
      const items = Array.from(menu.querySelectorAll('void-menu-item')).map((n) => n.textContent?.trim());
      expect(items).toEqual(['Put in message', 'Copy link to clipboard']);

      menu.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value: 'insert' } }));
      expect(onInsertReference).toHaveBeenCalledWith('@alice #sharkfin#42');

      menu.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value: 'copy' } }));
      expect(writeText).toHaveBeenLastCalledWith(
        expect.stringContaining('channel=sharkfin&message_id=42'),
      );
      expect(replyBtn.textContent?.trim()).toBe('Copied');
    } finally {
      Object.defineProperty(navigator, 'clipboard', {
        configurable: true,
        value: origClipboard,
      });
    }
  });

  it('uses the per-channel seq for reply references, permalinks, and data-message-seq', () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    const onInsertReference = vi.fn();
    const origClipboard = navigator.clipboard;
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    try {
      const el = renderInto(() => (
        <Message
          channel="sharkfin"
          messageId={9042}
          messageSeq={42}
          from="alice"
          body="seq me"
          sentAt="2026-03-15T09:14:00Z"
          onInsertReference={onInsertReference}
        />
      ));
      const row = el.querySelector('.sf-msg') as HTMLElement;
      expect(row.getAttribute('data-message-id')).toBe('9042');
      expect(row.getAttribute('data-message-seq')).toBe('42');
      const replyPopover = el.querySelector('void-popover.sf-msg__reply-popover') as HTMLElement;
      replyPopover.dispatchEvent(new CustomEvent('void-open', { bubbles: true }));
      const menu = replyPopover.querySelector('void-menu.sf-msg__reply-menu') as HTMLElement;
      menu.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value: 'insert' } }));
      expect(onInsertReference).toHaveBeenCalledWith('@alice #sharkfin#42');
      menu.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value: 'copy' } }));
      expect(writeText).toHaveBeenLastCalledWith(expect.stringContaining('channel=sharkfin&seq=42'));
    } finally {
      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: origClipboard });
    }
  });

  it('omits TTS button when speechSynthesis is unavailable and toggles Listen/Stop beside time when available', () => {
    const unsupportedEl = renderInto(() => (
      <Message channel="sharkfin" messageId={99} from="alice" body="Hello listener" sentAt="2026-03-15T09:14:00Z" />
    ));
    expect(unsupportedEl.querySelector('.sf-msg__footer')).toBeFalsy();
    expect(unsupportedEl.querySelector('.sf-msg__tts-btn')).toBeFalsy();

    class MockUtterance {
      text: string;
      lang = '';
      voice: any = null;
      onstart: (() => void) | null = null;
      onend: (() => void) | null = null;
      onerror: ((ev: any) => void) | null = null;
      constructor(text: string) {
        this.text = text;
      }
    }

    const speak = vi.fn();
    const cancel = vi.fn();
    const resume = vi.fn();
    vi.stubGlobal('SpeechSynthesisUtterance', MockUtterance);
    Object.defineProperty(window, 'speechSynthesis', {
      configurable: true,
      value: { speak, cancel, resume, getVoices: () => [] },
    });

    try {
      const el = renderInto(() => (
        <Message channel="sharkfin" messageId={100} from="alice" body="Hello **world**" sentAt="2026-03-15T09:14:00Z" />
      ));
      const ttsBtn = el.querySelector('.sf-msg__header .sf-msg__tts-btn') as HTMLElement;
      expect(ttsBtn).toBeTruthy();
      expect(el.querySelector('.sf-msg__footer')).toBeFalsy();
      expect(ttsBtn.getAttribute('aria-label')).toBe('Read message aloud');

      ttsBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(speak).toHaveBeenCalledTimes(1);
      expect(resume).toHaveBeenCalledTimes(1);
      const utt = speak.mock.calls[0][0] as MockUtterance;
      expect(utt.text).toBe('Hello world');
      expect(ttsBtn.textContent).toContain('Stop');
      expect(ttsBtn.getAttribute('aria-pressed')).toBe('true');

      // Surface speech errors beside the timestamp rather than failing silently.
      utt.onerror?.({ error: 'synthesis-failed' });
      flush();
      expect(el.querySelector('.sf-msg__tts-err')?.textContent).toContain('synthesis-failed');
      expect(ttsBtn.getAttribute('aria-pressed')).toBe('false');

      ttsBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(ttsBtn.getAttribute('aria-pressed')).toBe('true');
      ttsBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(cancel).toHaveBeenCalled();

      // Verify loading label renders cleanly while neural TTS is warming up.
      class PendingWorker {
        addEventListener() {}
        postMessage() {}
        terminate() {}
      }
      class DummyAudioContext {
        state = 'running';
        resume = vi.fn(async () => {});
        close = vi.fn(async () => {});
        createBuffer = vi.fn();
        createBufferSource = vi.fn();
      }
      vi.stubGlobal('Worker', PendingWorker);
      vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})));
      Object.defineProperty(window, 'AudioContext', {
        configurable: true,
        value: DummyAudioContext,
      });
      try {
        ttsBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
        expect(ttsBtn.textContent).toContain('Loading...');
        expect(ttsBtn.getAttribute('aria-label')).toBe('Cancel loading voice');
        ttsBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
        expect(ttsBtn.getAttribute('aria-pressed')).toBe('false');
      } finally {
        delete (window as any).AudioContext;
        vi.unstubAllGlobals();
      }
      expect(ttsBtn.getAttribute('aria-pressed')).toBe('false');
    } finally {
      resetTtsForTests();
      delete (window as any).speechSynthesis;
      vi.unstubAllGlobals();
    }
  });

  it('renders clickable #channel#id shorthand message refs via onNavigateDeepLink', () => {
    const onNavigateDeepLink = vi.fn();
    const el = renderInto(() => (
      <Message
        channel="general"
        messageId={10}
        from="alice"
        body="See #sharkfin#1442 for details"
        sentAt="2026-03-15T09:14:00Z"
        knownChannels={new Set(['general', 'sharkfin'])}
        onNavigateDeepLink={onNavigateDeepLink}
      />
    ));

    const refBtn = el.querySelector('button.sf-channel-ref--link') as HTMLButtonElement;
    expect(refBtn).toBeTruthy();
    expect(refBtn.textContent).toBe('#sharkfin#1442');
    refBtn.click();
    expect(onNavigateDeepLink).toHaveBeenCalledWith({ channel: 'sharkfin', seq: 1442 });
  });

  describe('View in channel', () => {
    const viewButton = (el: HTMLElement) =>
      el.querySelector('.sf-msg__actions void-button[aria-label="View in channel"]') as HTMLElement | null;

    it('is in the action bar of a Latest feed message and opens it in its channel', () => {
      const onNavigateDeepLink = vi.fn();
      const el = renderInto(() => (
        <Message
          channel="sharkfin"
          showChannelTag
          messageId={77}
          messageSeq={1442}
          from="alice"
          body="hello"
          sentAt="2026-03-15T09:14:00Z"
          onNavigateDeepLink={onNavigateDeepLink}
        />
      ));
      const btn = viewButton(el);
      expect(btn).toBeTruthy();
      expect(btn!.getAttribute('size')).toBe('sm');
      expect(btn!.getAttribute('variant')).toBe('ghost');
      expect(btn!.textContent!.trim()).toBe('View');
      // After Reply, the last item in the bar.
      expect(el.querySelector('.sf-msg__actions')!.lastElementChild).toBe(btn);
      btn!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(onNavigateDeepLink).toHaveBeenCalledWith({ channel: 'sharkfin', seq: 1442, messageId: undefined });
    });

    it('falls back to the message id when the message has no seq', () => {
      const onNavigateDeepLink = vi.fn();
      const el = renderInto(() => (
        <Message
          channel="sharkfin"
          showChannelTag
          messageId={77}
          from="alice"
          body="hello"
          sentAt="2026-03-15T09:14:00Z"
          onNavigateDeepLink={onNavigateDeepLink}
        />
      ));
      viewButton(el)!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(onNavigateDeepLink).toHaveBeenCalledWith({ channel: 'sharkfin', seq: undefined, messageId: 77 });
    });

    it('is not shown in a normal channel or DM view', () => {
      const el = renderInto(() => (
        <Message
          channel="sharkfin"
          messageId={77}
          messageSeq={1442}
          from="alice"
          body="hello"
          sentAt="2026-03-15T09:14:00Z"
          onNavigateDeepLink={vi.fn()}
        />
      ));
      expect(viewButton(el)).toBeNull();
    });
  });

  it('renders reaction pills with reactor tooltips and handles cancelable void-change toggle', () => {
    const onToggleReaction = vi.fn();
    const el = renderInto(() => (
      <Message
        channel="sharkfin"
        messageId={55}
        from="alice"
        body="nice release"
        sentAt="2026-12-12T10:00:00Z"
        currentUsername="kazw"
        canReact
        onToggleReaction={onToggleReaction}
        reactions={[
          { emoji: '👍', count: 1, users: ['kazw'] },
          { emoji: '👀', count: 2, users: ['alice', 'bob'] },
          { emoji: '🎉', count: 4, users: ['alice', 'bob', 'carol', 'dave'] },
          { emoji: '🚀', count: 6, users: ['u1', 'u2', 'u3', 'u4', 'u5', 'u6'] },
        ]}
      />
    ));

    expect(el.querySelector('void-reaction-bar.sf-msg__reactions')).toBeTruthy();
    const pills = Array.from(el.querySelectorAll('void-reaction')) as any[];
    expect(pills).toHaveLength(4);
    expect(pills[0].value ?? pills[0].getAttribute('value')).toBe('👍');
    expect(String(pills[0].count ?? pills[0].getAttribute('count'))).toBe('1');
    expect(Boolean(pills[0].pressed) || pills[0].hasAttribute('pressed')).toBe(true);
    expect(Boolean(pills[1].pressed) || pills[1].hasAttribute('pressed')).toBe(false);
    expect(Boolean(pills[1].disabled) || pills[1].hasAttribute('disabled')).toBe(false);

    const tooltips = Array.from(el.querySelectorAll('.sf-msg__reactions void-tooltip void-tooltip-content'));
    expect(tooltips.map((t) => t.textContent)).toEqual([
      'kazw',
      'alice and bob',
      'alice, bob, carol, and dave',
      'u1, u2, u3, u4 +2 more',
    ]);

    const changeEv = new CustomEvent('void-change', {
      bubbles: true,
      cancelable: true,
      detail: { value: '👀', pressed: true, count: 3 },
    });
    pills[1].dispatchEvent(changeEv);
    expect(changeEv.defaultPrevented).toBe(true);
    expect(onToggleReaction).toHaveBeenCalledWith(55, '👀');
  });

  it('lazily mounts void-emoji-picker when popover opens and dispatches toggle on void-select', () => {
    const onToggleReaction = vi.fn();
    const el = renderInto(() => (
      <Message
        channel="sharkfin"
        messageId={77}
        from="alice"
        body="react here"
        sentAt="2026-12-12T10:00:00Z"
        currentUsername="kazw"
        canReact
        onToggleReaction={onToggleReaction}
      />
    ));

    expect(el.querySelector('void-emoji-picker')).toBeFalsy();
    const popover = el.querySelector('.sf-msg__actions void-popover') as HTMLElement;
    expect(popover).toBeTruthy();
    expect(popover.hasAttribute('close-on-select')).toBe(true);

    popover.dispatchEvent(new CustomEvent('void-open', { bubbles: true, detail: { reason: 'trigger' } }));
    expect(el.querySelector('.sf-msg--picker-open')).toBeTruthy();
    const picker = popover.querySelector('void-emoji-picker') as HTMLElement;
    expect(picker).toBeTruthy();

    picker.dispatchEvent(new CustomEvent('void-select', {
      bubbles: true,
      detail: { value: '🔥', item: document.createElement('button'), label: 'fire' },
    }));
    expect(onToggleReaction).toHaveBeenCalledWith(77, '🔥');

    popover.dispatchEvent(new CustomEvent('void-close', { bubbles: true, detail: { reason: 'outside' } }));
    expect(el.querySelector('.sf-msg--picker-open')).toBeFalsy();
    expect(el.querySelector('void-emoji-picker')).toBeFalsy();
  });

  it('offers Message info in the Reply menu and marks the message active while shown', () => {
    const onShowInfo = vi.fn();
    const [active, setActive] = createSignal(false);
    const el = renderInto(() => (
      <Message
        channel="sharkfin"
        messageId={99}
        from="alice"
        body="popular"
        sentAt="2026-12-12T10:00:00Z"
        canReact={false}
        onShowInfo={onShowInfo}
        infoActive={active()}
        reactions={[{ emoji: '🚀', count: 1, users: ['u1'] }]}
      />
    ));
    const replyPopover = el.querySelector('void-popover.sf-msg__reply-popover') as HTMLElement;
    replyPopover.dispatchEvent(new CustomEvent('void-open', { bubbles: true }));
    const menu = replyPopover.querySelector('void-menu.sf-msg__reply-menu') as HTMLElement;
    const items = Array.from(menu.querySelectorAll('void-menu-item')).map((n) => n.textContent?.trim());
    expect(items).toEqual(['Copy link to clipboard', 'Message info']);

    menu.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value: 'info' } }));
    expect(onShowInfo).toHaveBeenCalledWith(99);

    expect(el.querySelector('.sf-msg--info-active')).toBeFalsy();
    setActive(true);
    flush();
    expect(el.querySelector('.sf-msg--info-active')).toBeTruthy();
  });

  it('has no tooltip on @handle mentions and highlights self when holding the handle', () => {
    const handlesBySlug = new Map([
      ['sharkfin', { slug: 'sharkfin', mode: 'exclusive' as const, holder: 'agent-sharkfin-antigravity', holderOnline: true }],
      ['hive', { slug: 'hive', mode: 'exclusive' as const }],
    ]);
    const el = renderInto(() => (
      <Message
        channel="sharkfin"
        messageId={101}
        from="kazw"
        body="cc @sharkfin and @hive"
        sentAt="2026-12-13T10:00:00Z"
        currentUsername="agent-sharkfin-antigravity"
        knownUsers={new Set(['sharkfin', 'hive', 'kazw'])}
        handlesBySlug={handlesBySlug}
      />
    ));
    const pills = Array.from(el.querySelectorAll('.sf-mention')) as HTMLElement[];
    expect(pills).toHaveLength(2);
    expect(pills[0].textContent).toBe('@sharkfin');
    expect(pills[0].classList.contains('sf-mention--self')).toBe(true);
    expect(pills[1].textContent).toBe('@hive');
    expect(pills[1].classList.contains('sf-mention--self')).toBe(false);
    // The card says who holds a handle.
    expect(el.querySelector('.sf-mention[title]')).toBeNull();
  });

  it('updates @handle self highlight when handlesBySlug loads or changes after render', () => {
    type H = { slug: string; mode: 'exclusive'; holder?: string; holderOnline?: boolean };
    const [handles, setHandles] = createSignal<ReadonlyMap<string, H> | undefined>(undefined);
    const el = renderInto(() => (
      <Message
        from="kazw"
        body="cc @sharkfin"
        sentAt="2026-12-13T10:00:00Z"
        currentUsername="agent-sharkfin-claude"
        knownUsers={new Set(['sharkfin', 'kazw'])}
        handlesBySlug={handles()}
      />
    ));
    const pill = () => el.querySelector('.sf-mention') as HTMLElement;
    expect(pill().classList.contains('sf-mention--self')).toBe(false);

    // Late load: handle held by the current user.
    setHandles(new Map([['sharkfin', { slug: 'sharkfin', mode: 'exclusive', holder: 'agent-sharkfin-claude', holderOnline: true }]]));
    flush();
    expect(pill().classList.contains('sf-mention--self')).toBe(true);

    // Live handle.changed: holder moves to someone else.
    setHandles(new Map([['sharkfin', { slug: 'sharkfin', mode: 'exclusive', holder: 'agent-sharkfin-antigravity', holderOnline: false }]]));
    flush();
    expect(pill().classList.contains('sf-mention--self')).toBe(false);
  });

  it('hides reaction pickers and disables reaction pills in read-only mode', () => {
    const onToggleReaction = vi.fn();
    const el = renderInto(() => (
      <Message
        channel="sharkfin"
        messageId={88}
        from="alice"
        body="archived"
        sentAt="2026-12-12T10:00:00Z"
        currentUsername="kazw"
        canReact={false}
        onToggleReaction={onToggleReaction}
        reactions={[{ emoji: '👍', count: 1, users: ['alice'] }]}
      />
    ));

    expect(el.querySelector('void-popover.sf-msg__react-popover')).toBeFalsy();
    const pill = el.querySelector('void-reaction') as any;
    expect(pill).toBeTruthy();
    expect(Boolean(pill.disabled) || pill.hasAttribute('disabled')).toBe(true);

    pill.dispatchEvent(new CustomEvent('void-change', { bubbles: true, cancelable: true }));
    expect(onToggleReaction).not.toHaveBeenCalled();
  });

  it('floats the compact bar on the side where it fits inside the list', () => {
    const scroller = { top: 60, bottom: 700 };
    const bar = 40;
    // A message in the middle of the list -> just below it.
    expect(computeCompactActionsPlacement({ top: 300, bottom: 360 }, scroller, bar)).toBe('bottom');
    // The first visible message, right at the top of the list -> below, so the bar isn't clipped.
    expect(computeCompactActionsPlacement({ top: 60, bottom: 120 }, scroller, bar)).toBe('bottom');
    // A message scrolled half off the top -> below.
    expect(computeCompactActionsPlacement({ top: 30, bottom: 90 }, scroller, bar)).toBe('bottom');
    // The newest message, at the bottom of the list -> just above it.
    expect(computeCompactActionsPlacement({ top: 620, bottom: 700 }, scroller, bar)).toBe('top');
    // Too little room below for the whole bar -> above.
    expect(computeCompactActionsPlacement({ top: 500, bottom: 670 }, scroller, bar)).toBe('top');
    // Tall message whose bottom is visible while its top is scrolled off -> below.
    expect(computeCompactActionsPlacement({ top: -300, bottom: 500 }, scroller, bar)).toBe('bottom');
    // Tall message whose top is visible while its bottom runs below the list -> above.
    expect(computeCompactActionsPlacement({ top: 120, bottom: 900 }, scroller, bar)).toBe('top');
    // The only message, filling the list: no room either side -> overlay.
    expect(computeCompactActionsPlacement({ top: 60, bottom: 700 }, scroller, bar)).toBe('overlay');
    // Tall message spanning the whole list -> overlay.
    expect(computeCompactActionsPlacement({ top: -150, bottom: 950 }, scroller, bar)).toBe('overlay');
  });

  it('assumes the thumb-sized bar height on a touch screen when the bar cannot be measured', () => {
    expect(compactActionsFallbackHeight(false)).toBe(40);
    expect(compactActionsFallbackHeight(true)).toBe(54);
  });

  it('keeps the bar of a tapped message until the next tap elsewhere', () => {
    const el = renderInto(() => <Message from="alice" body="hello" sentAt="2026-12-12T10:00:00Z" />);
    const msgEl = el.querySelector('.sf-msg') as HTMLDivElement;
    const pointer = (type: string, pointerType: string) => {
      const e = new Event(type, { bubbles: true });
      Object.defineProperty(e, 'pointerType', { value: pointerType });
      return e;
    };

    msgEl.dispatchEvent(pointer('pointerup', 'mouse'));
    expect(msgEl.classList.contains('sf-msg--touched')).toBe(false);

    msgEl.dispatchEvent(pointer('pointerup', 'touch'));
    expect(msgEl.classList.contains('sf-msg--touched')).toBe(true);
    // A tap inside the message (on one of its buttons) keeps it.
    msgEl.querySelector('.sf-msg__text')!.dispatchEvent(pointer('pointerdown', 'touch'));
    expect(msgEl.classList.contains('sf-msg--touched')).toBe(true);
    document.body.dispatchEvent(pointer('pointerdown', 'touch'));
    expect(msgEl.classList.contains('sf-msg--touched')).toBe(false);
  });

  it('hears a tap on the row itself, even when an ancestor stops it from reaching the document', () => {
    const el = renderInto(() => <Message from="alice" body="hello" sentAt="2026-12-12T10:00:00Z" />);
    document.body.appendChild(el);
    try {
      // A non-Solid ancestor (a scroller, a dialog) that keeps pointerup to itself.
      el.addEventListener('pointerup', (e) => e.stopPropagation());
      const msgEl = el.querySelector('.sf-msg') as HTMLDivElement;
      const tap = new Event('pointerup', { bubbles: true });
      Object.defineProperty(tap, 'pointerType', { value: 'touch' });
      msgEl.querySelector('.sf-msg__text')!.dispatchEvent(tap);
      expect(msgEl.classList.contains('sf-msg--touched')).toBe(true);
    } finally {
      el.remove();
    }
  });

  it('updates data-actions-pos on mouseenter/mouseleave in compact viewport', () => {
    const origMatchMedia = window.matchMedia;
    window.matchMedia = vi.fn().mockImplementation((query: string) => ({
      matches: query === '(max-width: 640px)',
      media: query,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    })) as unknown as typeof window.matchMedia;

    try {
      const scroller = document.createElement('div');
      scroller.className = 'sf-messages';
      scroller.getBoundingClientRect = () => ({
        top: 50, bottom: 650, left: 0, right: 500, width: 500, height: 600, x: 0, y: 50, toJSON: () => {},
      });

      let msgTop = -200;
      let msgBottom = 900;
      render(() => (
        <Message
          channel="sharkfin"
          messageId={90}
          from="alice"
          body="very long message"
          sentAt="2026-12-12T10:00:00Z"
        />
      ), scroller);

      const msgEl = scroller.querySelector('.sf-msg') as HTMLDivElement;
      msgEl.getBoundingClientRect = () => ({
        top: msgTop, bottom: msgBottom, left: 0, right: 500, width: 500, height: msgBottom - msgTop, x: 0, y: msgTop, toJSON: () => {},
      });

      msgEl.dispatchEvent(new MouseEvent('mouseenter', { bubbles: false }));
      expect(msgEl.getAttribute('data-actions-pos')).toBe('overlay');

      msgTop = 100;
      msgBottom = 900;
      scroller.dispatchEvent(new Event('scroll'));
      expect(msgEl.getAttribute('data-actions-pos')).toBe('top');

      msgTop = -200;
      msgBottom = 500;
      scroller.dispatchEvent(new Event('scroll'));
      expect(msgEl.getAttribute('data-actions-pos')).toBe('bottom');

      msgEl.dispatchEvent(new MouseEvent('mouseleave', { bubbles: false }));
      expect(msgEl.getAttribute('data-actions-pos')).toBeNull();
    } finally {
      window.matchMedia = origMatchMedia;
    }
  });
});

describe('Message inline timestamps', () => {
  const iso = '2026-03-15T09:14Z';
  const renderBody = (body: string) =>
    renderInto(() => <Message from="alice" body={body} sentAt="2026-03-15T09:14:00Z" />);

  it('renders a localized time with a tooltip', () => {
    const el = renderBody(`ship at **${iso}** please`);
    const time = el.querySelector('.sf-msg__text time.sf-timestamp');
    expect(time?.getAttribute('datetime')).toBe(iso);
    expect(time?.textContent).toBe(formatLocalizedTimestamp(iso));
    expect(
      time?.closest('void-tooltip')?.querySelector('void-tooltip-content')?.textContent,
    ).toBe(formatTimestampTooltip(iso));
  });

  it('follows the host hour cycle', () => {
    const el = renderBody(`at ${iso}`);
    for (const hc of ['h23', 'h12'] as const) {
      document.documentElement.dataset.hourCycle = hc;
      syncHostHourCycle();
      expect(el.querySelector('time.sf-timestamp')?.textContent).toBe(formatLocalizedTimestamp(iso, undefined, hc));
    }
    delete document.documentElement.dataset.hourCycle;
    syncHostHourCycle();
  });

  it('leaves code, URLs and bare dates as written', () => {
    const body = `\`${iso}\`\n\n\`\`\`\n${iso}\n\`\`\`\n\nhttps://x.test/?t=${iso} on 2026-03-15`;
    const el = renderBody(body);
    expect(el.querySelector('time.sf-timestamp')).toBeNull();
  });

  it('copies the raw body', () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    const el = renderBody(`at ${iso}`);
    el.querySelector('void-button[aria-label="Copy message text"]')!.dispatchEvent(new CustomEvent('void-click'));
    expect(writeText).toHaveBeenCalledWith(`at ${iso}`);
  });

  it('does not self-highlight body text outside an explicit mention list', () => {
    const handles = new Map([
      ['sharkfin', { slug: 'sharkfin', mode: 'exclusive', holder: 'kazw', holderOnline: true }],
    ]);
    const render = (mentions?: string[]) =>
      renderInto(() => (
        <Message
          from="flow"
          body="@all @kazw @sharkfin"
          sentAt="2026-12-15T09:14:00Z"
          mentions={mentions}
          mentionsExplicit
          currentUsername="kazw"
          knownUsers={new Set(['kazw', 'bob', 'sharkfin'])}
          handlesBySlug={handles}
        />
      ));
    for (const mentions of [undefined, ['bob']]) {
      const el = render(mentions);
      expect(el.querySelector('.sf-msg--mentioned')).toBeFalsy();
      expect(el.querySelector('.sf-mention--self')).toBeFalsy();
    }
    const listed = render(['sharkfin']);
    expect([...listed.querySelectorAll('.sf-mention--self')].map((e) => e.textContent)).toEqual(['@sharkfin']);
    expect(render(['kazw']).querySelector('.sf-msg--mentioned')).toBeTruthy();
  });
});

describe('Message scoped package paths', () => {
  it('does not render scoped packages as mention pills or highlight the message', () => {
    const el = renderInto(() => (
      <Message from="alice" body="update @kazw/auth and @voidable/ui@0.23.0" sentAt="2026-03-15T09:14:00Z" currentUsername="kazw" />
    ));
    expect(el.querySelector('.sf-mention')).toBeFalsy();
    expect(el.querySelector('.sf-msg--mentioned')).toBeFalsy();
  });

  it('still renders and highlights the real mention in mixed text', () => {
    const el = renderInto(() => (
      <Message from="alice" body="update @kazw/auth, @kazw" sentAt="2026-03-15T09:14:00Z" currentUsername="kazw" />
    ));
    expect(el.querySelectorAll('.sf-mention').length).toBe(1);
    expect(el.querySelector('.sf-mention--self')?.textContent).toBe('@kazw');
    expect(el.querySelector('.sf-msg--mentioned')).toBeTruthy();
  });
});
