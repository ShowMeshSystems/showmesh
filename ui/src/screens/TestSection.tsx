import type { ReactNode } from 'react'
import type { ScopeGateResult } from '../domain/session'
import { RuledStrip, Section } from '../kit'

/** The shared frame for a node page's test sections: a title, one line about the output, and the permission reason. */
export function TestSection({ id, title, detail, gate, children }: { id: string; title: string; detail: string; gate: ScopeGateResult; children: ReactNode }) {
  return (
    <Section id={id} title={title} detail={detail}>
      {!gate.allowed && <RuledStrip absence="unavailable" label="Not allowed" fact={gate.reason} />}
      {children}
    </Section>
  )
}
