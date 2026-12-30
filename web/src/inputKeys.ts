import type { QueuedInput } from './api'

export type InputPreferences = {
  sendKey: 'enter' | 'modifier'
  streamingBehavior: QueuedInput['mode']
}

export function inputKeys({sendKey, streamingBehavior}: InputPreferences) {
  const modifier = 'Ctrl / ⌘ + Enter'
  const send = sendKey === 'modifier' ? modifier : 'Enter'
  const reverse = 'Ctrl / ⌘ + Shift + Enter'
  const followUp = streamingBehavior === 'followUp'
  return {
    send,
    newline: sendKey === 'modifier' ? 'Enter' : modifier,
    steer: followUp ? reverse : send,
    followUp: followUp ? send : reverse,
  }
}
