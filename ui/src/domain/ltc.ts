import type { components } from '../api/generated/schema'

export type LtcFrameRate = NonNullable<components['schemas']['NodeLtcTestStartRequest']['frameRate']>

/** The supported timecode frame rates, in the order the settings screens list them. */
export const LTC_FRAME_RATES = ['30', '29.97', '25', '24'] as const satisfies readonly LtcFrameRate[]

export const LTC_TIMECODE = /^\d{2}:\d{2}:\d{2}:\d{2}$/
