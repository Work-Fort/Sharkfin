// SPDX-License-Identifier: Apache-2.0
interface InputBarProps {
  channel: string;
  onSend: (body: string) => void;
}

export function InputBar(props: InputBarProps) {
  return (
    <div class="sf-input">
      <void-compose-input
        aria-label={`Message #${props.channel}`}
        placeholder={`Message #${props.channel}`}
        on:void-submit={(e: CustomEvent<{ value: string }>) => {
          const text = e.detail.value.trim();
          if (text) props.onSend(text);
        }}
      />
    </div>
  );
}
