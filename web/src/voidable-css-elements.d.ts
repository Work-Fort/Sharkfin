// SPDX-License-Identifier: Apache-2.0
import type { JSX } from '@solidjs/web';

declare module '@solidjs/web' {
  namespace JSX {
    interface IntrinsicElements {
      'void-section': JSX.HTMLAttributes<HTMLElement> & {
        divided?: boolean;
        gap?: 'inside' | 'stack' | 'group';
      };
      'void-section-head': JSX.HTMLAttributes<HTMLElement>;
      'void-stack': JSX.HTMLAttributes<HTMLElement> & {
        gap?: 'tight' | 'inside' | 'stack' | 'group' | 'section';
        sticky?: 'always';
      };
      'void-empty': JSX.HTMLAttributes<HTMLElement> & {
        bordered?: boolean;
        size?: 'sm' | 'md';
      };
      'void-actions': JSX.HTMLAttributes<HTMLElement>;
      'void-spacer': JSX.HTMLAttributes<HTMLElement>;
      'void-row': JSX.HTMLAttributes<HTMLElement>;
      'void-row-text': JSX.HTMLAttributes<HTMLElement>;
      'void-rows': JSX.HTMLAttributes<HTMLElement>;
      'void-brand': JSX.HTMLAttributes<HTMLElement>;
      'void-reaction-bar': JSX.HTMLAttributes<HTMLElement>;
      'void-mermaid': JSX.HTMLAttributes<HTMLElement> & {
        'show-source'?: boolean;
        'max-chars'?: number;
        'max-edges'?: number;
      };
      'void-mermaid-source-trigger': JSX.HTMLAttributes<HTMLElement>;
      'void-mermaid-copy': JSX.HTMLAttributes<HTMLElement>;
      'void-prose': JSX.HTMLAttributes<HTMLElement> & {
        compact?: boolean;
        width?: 'full';
        preserve?: boolean;
      };
    }
  }
}
