// SPDX-License-Identifier: Apache-2.0
import { For, Show, createMemo, createSignal, onCleanup, type JSX } from 'solid-js';
import '../styles/markdown.css';
import { formatTime, initialsFor } from '../lib/date';
import { buildMessagePermalink } from '../lib/deeplink';
import { parseMessageSegments } from '../lib/mentions';
import { MarkdownContent } from './markdown-content';

const BADGED_TYPES = new Set(['agent', 'service', 'bot']);
const ALERT_LINE_RE = /^\[(FIRING|RESOLVED)(?::(\d+))?\]\s+([^\n]+)(?:\n([\s\S]*))?$/i;

interface ParsedAlert {
  status: 'FIRING' | 'RESOLVED';
  badge: string;
  title: string;
  details: string;
}

function parseAlertBody(body: string): ParsedAlert | null {
  const match = body.match(ALERT_LINE_RE);
  if (!match) return null;
  const status = match[1].toUpperCase() as 'FIRING' | 'RESOLVED';
  const count = match[2];
  return {
    status,
    badge: count ? `${status}:${count}` : status,
    title: match[3].trim(),
    details: (match[4] ?? '').trim(),
  };
}

interface MessageProps {
  channel?: string;
  messageId?: number;
  highlighted?: boolean;
  from: string;
  fromType?: string;
  body: string;
  sentAt: string;
  continuation?: boolean;
  mentions?: string[];
  currentUsername?: string;
  knownUsers?: ReadonlySet<string>;
  knownChannels?: ReadonlySet<string>;
  onSelectChannel?: (channel: string) => void;
}

export function Message(props: MessageProps) {
  const [copiedAction, setCopiedAction] = createSignal<'text' | 'link' | null>(null);
  let copiedTimer: ReturnType<typeof setTimeout> | undefined;

  onCleanup(() => clearTimeout(copiedTimer));

  function copyWithFeedback(kind: 'text' | 'link', value: string) {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(value).catch(() => {});
    }
    clearTimeout(copiedTimer);
    setCopiedAction(kind);
    copiedTimer = setTimeout(() => {
      setCopiedAction((cur) => (cur === kind ? null : cur));
    }, 1500);
  }

  const alert = createMemo(() => parseAlertBody(props.body));
  const isSelfMentioned = createMemo(() => {
    const me = props.currentUsername;
    if (!me || props.from === me) return false;
    if (props.mentions?.includes(me)) return true;
    const escaped = me.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    return new RegExp(`(?:^|[\\s(\\[{"'])@${escaped}(?=$|[^a-zA-Z0-9_-])`).test(props.body);
  });

  const renderRichText = (text: string): JSX.Element => (
    <For each={parseMessageSegments(text, props.knownUsers, props.knownChannels)}>
      {(seg) => {
        if (seg.type === 'mention') {
          const isSelf = seg.value.toLowerCase() === 'all' || props.currentUsername === seg.value;
          return (
            <span class={isSelf ? 'sf-mention sf-mention--self' : 'sf-mention'}>
              @{seg.value}
            </span>
          );
        }
        if (seg.type === 'channel') {
          if (seg.navigable && props.onSelectChannel) {
            return (
              <button
                type="button"
                class="sf-channel-ref sf-channel-ref--link"
                on:click={() => props.onSelectChannel!(seg.value)}
              >
                #{seg.value}
              </button>
            );
          }
          return <span class="sf-channel-ref">#{seg.value}</span>;
        }
        return <>{seg.value}</>;
      }}
    </For>
  );

  return (
    <div
      class={`sf-msg${props.continuation ? ' sf-msg--cont' : ''}${
        props.highlighted ? ' sf-msg--highlighted' : ''
      }${isSelfMentioned() ? ' sf-msg--mentioned' : ''}`}
      data-message-id={props.messageId}
    >
      <div class="sf-msg__actions" role="toolbar" aria-label="Message actions">
        <void-button
          size="sm"
          variant="ghost"
          aria-label="Copy message text"
          on:void-click={() => copyWithFeedback('text', props.body)}
        >
          {copiedAction() === 'text' ? 'Copied' : 'Copy'}
        </void-button>
        <Show when={props.channel && props.messageId != null}>
          <void-button
            size="sm"
            variant="ghost"
            aria-label="Copy message link"
            on:void-click={() => copyWithFeedback('link', buildMessagePermalink(props.channel!, props.messageId!))}
          >
            {copiedAction() === 'link' ? 'Copied' : 'Link'}
          </void-button>
        </Show>
      </div>
      <void-avatar
        class={`sf-msg__avatar${props.continuation ? ' sf-msg__avatar--hidden' : ''}`}
        initials={initialsFor(props.from)}
        alt={props.from}
        size="md"
      />
      <div class="sf-msg__body">
        <Show when={!props.continuation}>
          <div class="sf-msg__header">
            <span class="sf-msg__author">{props.from}</span>
            <Show when={props.fromType && BADGED_TYPES.has(props.fromType)}>
              <void-badge size="sm" variant="outline" color="info">{props.fromType}</void-badge>
            </Show>
            <span class="sf-msg__time">{formatTime(props.sentAt)}</span>
          </div>
        </Show>
        <Show
          when={alert()}
          fallback={
            <div class="sf-msg__text">
              <MarkdownContent content={props.body} renderText={renderRichText} />
            </div>
          }
        >
          {(parsed) => (
            <div class={`sf-msg__alert sf-msg__alert--${parsed().status.toLowerCase()}`}>
              <div class="sf-msg__alert-head">
                <void-badge
                  size="sm"
                  variant="filled"
                  color={parsed().status === 'FIRING' ? 'error' : 'success'}
                >
                  {parsed().badge}
                </void-badge>
                <span class="sf-msg__alert-title">{parsed().title}</span>
              </div>
              <Show when={parsed().details}>
                <div class="sf-msg__text sf-msg__alert-details">{parsed().details}</div>
              </Show>
            </div>
          )}
        </Show>
      </div>
    </div>
  );
}
