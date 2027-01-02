// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createSignal, onCleanup } from 'solid-js';
import type { Channel, DM, Handle, MessageReference, User } from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { channelLabelOf } from '../lib/channel-tree';
import type { DeepLinkTarget } from '../lib/deeplink';
import { voidEvents } from '../lib/void-events';
import type { RefreshLink } from './attachments';
import { Message } from './message';

/** The message whose references are listed. */
export interface ReferencesTarget {
  channel: string;
  seq: number;
}

interface ReferencesDialogProps {
  /** null: closed. */
  target: ReferencesTarget | null;
  channels: Channel[];
  dms: DM[];
  knownUsers?: ReadonlySet<string>;
  usersByName?: ReadonlyMap<string, User>;
  handlesBySlug?: ReadonlyMap<string, Handle>;
  knownChannels?: ReadonlySet<string>;
  channelAliases?: ReadonlyMap<string, string>;
  currentUsername?: string;
  currentUserType?: string;
  refreshLink?: RefreshLink;
  onNavigateDeepLink: (target: DeepLinkTarget) => void;
  onClose: () => void;
}

/** The later messages that link to a message, oldest first. */
export function ReferencesDialog(props: ReferencesDialogProps) {
  const [items, setItems] = createSignal<MessageReference[]>([]);
  const [loading, setLoading] = createSignal(false);
  const [failed, setFailed] = createSignal(false);
  const [cursor, setCursor] = createSignal<string | undefined>(undefined);
  /** Goes up whenever the list starts afresh or closes: an answer to an earlier one is dropped. */
  let run = 0;
  /** The target's channel: by UUID after the first page, so that a rename in between doesn't matter. */
  let channel = '';
  onCleanup(() => run++);

  createEffect(
    () => props.target,
    (target) => {
      run++;
      setItems([]);
      setCursor(undefined);
      setFailed(false);
      setLoading(false);
      if (!target) return;
      channel = target.channel;
      void load(target.seq, undefined);
    },
  );

  async function load(seq: number, after: string | undefined): Promise<void> {
    const mine = run;
    setLoading(true);
    setFailed(false);
    try {
      const page = await getClient().listMessageReferences(channel, seq, after ? { cursor: after } : {});
      if (mine !== run) return;
      channel = page.targetChannelUuid || channel;
      setItems((had) => {
        const ids = new Set(had.map((r) => r.message.id));
        return [...had, ...page.references.filter((r) => !ids.has(r.message.id))];
      });
      setCursor(page.nextCursor);
    } catch {
      if (mine === run) setFailed(true);
    } finally {
      if (mine === run) setLoading(false);
    }
  }

  function loadMore() {
    const after = cursor();
    if (props.target && after && !loading()) void load(props.target.seq, after);
  }

  const label = (r: MessageReference) => {
    const dm = props.dms.find((x) => x.channel === r.message.channel);
    if (dm) return `@${dm.participant ?? dm.participants.join(', ')}`;
    const known = props.channels.some((c) => c.name === r.message.channel);
    return `#${known ? channelLabelOf(props.channels, r.message.channel) : (r.channelDisplayName ?? r.message.channel)}`;
  };

  function navigate(target: DeepLinkTarget) {
    props.onClose();
    props.onNavigateDeepLink(target);
  }

  return (
    <void-dialog
      class="sf-refs"
      size="lg"
      open={props.target != null || undefined}
      ref={voidEvents('void-dialog', {
        'void-close': (e) => {
          if (e.target === e.currentTarget) props.onClose();
        },
      })}
    >
      <void-dialog-title>References</void-dialog-title>
      <void-dialog-body>
        <Show when={props.target}>
          <h3 class="sf-refs__heading">Referenced by</h3>
          <Show when={items().length > 0}>
            <div class="sf-refs__list" role="list" aria-label="Referenced by">
              <For each={items()} keyed={(r) => r.message.id}>
                {(r) => (
                  <div class="sf-refs__item" role="listitem">
                    <div class="sf-refs__context">
                      <span class="sf-refs__channel">{label(r())}</span>
                      <void-button
                        class="sf-refs__view"
                        size="sm"
                        variant="outline"
                        ref={voidEvents('void-button', {
                          'void-click': () => {
                            const { channel: source, seq, id } = r().message;
                            navigate({ channel: source, ...(seq ? { seq } : { messageId: id }) });
                          },
                        })}
                      >
                        View in channel
                      </void-button>
                    </div>
                    <Message
                      messageId={r().message.id}
                      messageSeq={r().message.seq}
                      from={r().message.from}
                      fromType={r().message.fromType}
                      sender={props.usersByName?.get(r().message.from)}
                      senderMetadata={r().message.metadata?.sender_metadata}
                      body={r().message.body}
                      customEmojiSpans={r().message.customEmojiSpans}
                      customEmojis={r().message.customEmojis}
                      sticker={r().message.sticker}
                      attachments={r().message.attachments}
                      refreshLink={props.refreshLink}
                      sentAt={r().message.sentAt}
                      metadata={r().message.metadata}
                      serviceCard={r().message.serviceCard}
                      promptResponses={r().message.promptResponses}
                      checklistState={r().message.checklistState}
                      currentUsername={props.currentUsername}
                      currentUserType={props.currentUserType}
                      knownUsers={props.knownUsers}
                      usersByName={props.usersByName}
                      handlesBySlug={props.handlesBySlug}
                      knownChannels={props.knownChannels}
                      channelAliases={props.channelAliases}
                      onSelectChannel={(name) => navigate({ channel: name })}
                      onNavigateDeepLink={navigate}
                    />
                  </div>
                )}
              </For>
            </div>
          </Show>
          <Show when={failed()}>
            <div class="sf-refs__notice" role="alert">Could not load references.</div>
          </Show>
          <Show when={loading() && items().length === 0}>
            <div class="sf-refs__notice sf-muted" role="status">Loading…</div>
          </Show>
          <Show when={!loading() && !failed() && items().length === 0 && !cursor()}>
            <div class="sf-refs__notice sf-muted">No later messages link here.</div>
          </Show>
          <Show when={cursor()}>
            <void-button
              class="sf-refs__more"
              size="sm"
              variant="outline"
              disabled={loading() || undefined}
              ref={voidEvents('void-button', { 'void-click': loadMore })}
            >
              {loading() ? 'Loading…' : 'Load more'}
            </void-button>
          </Show>
        </Show>
      </void-dialog-body>
    </void-dialog>
  );
}
