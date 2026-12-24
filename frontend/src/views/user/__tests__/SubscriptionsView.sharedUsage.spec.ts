import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import SubscriptionsView from '../SubscriptionsView.vue'

const { getMySubscriptions, getSharedAccountUsage, getResetVote, listQuotaTrades, showError } = vi.hoisted(() => ({
  getMySubscriptions: vi.fn(), getSharedAccountUsage: vi.fn(), getResetVote: vi.fn(), listQuotaTrades: vi.fn(), showError: vi.fn()
}))
vi.mock('@/api/quotaTrades', () => ({ listQuotaTrades }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))
vi.mock('@/stores/subscriptions', () => ({ useSubscriptionStore: () => ({ fetchActiveSubscriptions: vi.fn().mockResolvedValue([]) }) }))
vi.mock('@/api/subscriptions', () => ({ default: { getMySubscriptions, getSharedAccountUsage, getResetVote } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))
vi.mock('vue-i18n', async importOriginal => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key })
}))
enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  getMySubscriptions.mockReset()
  getSharedAccountUsage.mockReset().mockResolvedValue({ status: 'no_data', reset_credits: null, seven_day: null, credits: null, updated_at: null, refresh_available_at: null })
  getResetVote.mockReset().mockResolvedValue({ required_count: 2, member_count: 2, can_create: false, blocked_reason: null, proposal: null })
  listQuotaTrades.mockReset().mockResolvedValue({
    enabled: true, items: [], total: 0,
    quota: { base_limit_usd: 100, adjustment_usd: 0, frozen_usd: 20, used_usd: 30, available_usd: 50 }
  })
  showError.mockReset()
})
afterEach(() => vi.useRealTimers())

const subscription = (usage: number) => ({
  id: 1, quota_trading_enabled: true, status: 'active', expires_at: '2099-01-01T00:00:00Z', daily_usage_usd: usage,
  group: { platform: 'openai', daily_limit_usd: 10 }
})
const openWithPanels = () => mount(SubscriptionsView, { global: { stubs: {
  Icon: true, HelpTooltip: true, ConfirmDialog: true, BaseDialog: true
} } })
const open = () => mount(SubscriptionsView, { global: { stubs: {
  AppLayout: { template: '<div><slot /></div>' }, Icon: true, QuotaTradePanel: true,
  SharedAccountUsage: { name: 'SharedAccountUsage', props: ['subscriptionId', 'expiresAt', 'refreshKey'], template: '<section />' }
} } })

const ordinary = {
  id: 2, status: 'active', expires_at: '2099-01-01T00:00:00Z', weekly_usage_usd: 75,
  group: { name: 'Ordinary', platform: 'openai', weekly_limit_usd: 100 },
  effective_weekly_limit_usd: 0, quota_adjustment_usd: 50, quota_frozen_usd: 150
}

describe('my subscriptions shared usage', () => {
  it('uses original limits and starts no carpool components, requests or timers without explicit opt-in', async () => {
    getMySubscriptions.mockResolvedValue([
      ordinary,
      { ...ordinary, id: 3, quota_trading_enabled: false, group: { ...ordinary.group, weekly_limit_usd: 0 } },
      { ...ordinary, id: 4, quota_trading_enabled: 'true' }
    ])
    const wrapper = openWithPanels()
    await flushPromises()
    const cards = wrapper.findAll('.grid > .overflow-hidden')
    expect(cards[0]!.text()).toContain('$75.00 / $100.00')
    expect(cards[0]!.get('.bg-orange-500').attributes('style')).toContain('width: 75%')
    expect(cards[1]!.text()).toContain('userSubscriptions.unlimited')
    expect(cards[1]!.text()).not.toContain('userSubscriptions.weekly')
    expect(wrapper.text()).not.toContain('userSubscriptions.personalQuota')
    for (const name of ['SharedAccountUsage', 'ResetVotePanel', 'QuotaTradePanel']) {
      expect(wrapper.findComponent({ name }).exists()).toBe(false)
    }
    expect(vi.getTimerCount()).toBe(0)
    await vi.advanceTimersByTimeAsync(120_000)
    expect(getMySubscriptions).toHaveBeenCalledTimes(1)
    expect(getSharedAccountUsage).not.toHaveBeenCalled()
    expect(getResetVote).not.toHaveBeenCalled()
    expect(listQuotaTrades).not.toHaveBeenCalled()
  })

  it('polls only the enabled subscription and aborts its panels when a fresh DTO omits the flag', async () => {
    const enabled = { ...ordinary, id: 1, quota_trading_enabled: true }
    getMySubscriptions.mockResolvedValueOnce([ordinary, enabled]).mockResolvedValue([ordinary, { ...ordinary, id: 1 }])
    const wrapper = openWithPanels()
    await flushPromises()
    const cards = wrapper.findAll('.grid > .overflow-hidden')
    expect(cards[0]!.text()).not.toContain('userSubscriptions.personalQuota')
    expect(cards[0]!.text()).toContain('$75.00 / $100.00')
    expect(cards[1]!.text()).toContain('userSubscriptions.personalQuota')
    expect(cards[1]!.text()).toContain('$30.00 / $80.00')
    expect(cards[1]!.find('[data-test="reset-vote-panel"]').exists()).toBe(true)
    await vi.advanceTimersByTimeAsync(30_000)
    expect(getSharedAccountUsage.mock.calls.map(([id]) => id)).toEqual([1])
    expect(getResetVote.mock.calls.map(([id]) => id)).toEqual([1, 1, 1, 1])
    expect(listQuotaTrades.mock.calls.map(([id]) => id)).toEqual([1, 1])
    wrapper.getComponent({ name: 'QuotaTradePanel' }).vm.$emit('changed')
    await flushPromises()
    expect(cards[1]!.text()).toContain('$75.00 / $100.00')
    expect(wrapper.find('h4').exists()).toBe(false)
    expect(getSharedAccountUsage.mock.calls[0]![1].signal.aborted).toBe(true)
    expect(getResetVote.mock.calls.at(-1)![1].signal.aborted).toBe(true)
    expect(listQuotaTrades.mock.calls.at(-1)![2].signal.aborted).toBe(true)
    expect(vi.getTimerCount()).toBe(0)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(getResetVote).toHaveBeenCalledTimes(4)
    expect(listQuotaTrades).toHaveBeenCalledTimes(2)
  })

  it.each([{ status: 403, reason: 'ACCESS_DENIED' }, { status: 503, reason: 'CARPOOL_DISABLED' }])(
    'keeps carpool features on non-terminal shared and vote errors %o', async error => {
      getMySubscriptions.mockResolvedValue([subscription(2)])
      getSharedAccountUsage.mockRejectedValueOnce(error)
      getResetVote.mockRejectedValueOnce(error)
      const wrapper = openWithPanels()
      await flushPromises()
      await vi.advanceTimersByTimeAsync(30_000)
      expect(wrapper.find('[data-test="reset-vote-panel"]').exists()).toBe(true)
      expect(getResetVote).toHaveBeenCalledTimes(4)
      expect(listQuotaTrades).toHaveBeenCalledTimes(2)
    }
  )

  it.each(['shared usage', 'reset vote'])('restores original usage and stops polling on a %s CARPOOL_DISABLED 403', async source => {
    getMySubscriptions.mockResolvedValue([{ ...ordinary, quota_trading_enabled: true }])
    const wrapper = openWithPanels()
    await flushPromises()
    expect(wrapper.text()).toContain('$30.00 / $80.00')
    const denied = { status: 403, reason: 'CARPOOL_DISABLED' }
    if (source === 'shared usage') {
      getSharedAccountUsage.mockRejectedValueOnce(denied)
      getMySubscriptions.mockRejectedValueOnce(new Error('offline'))
      wrapper.getComponent({ name: 'SharedAccountUsage' }).vm.$emit('reset-completed', 42)
    } else {
      getResetVote.mockRejectedValueOnce(denied)
      await vi.advanceTimersByTimeAsync(10_000)
    }
    await flushPromises()
    expect(wrapper.text()).toContain('$75.00 / $100.00')
    expect(wrapper.text()).not.toContain('userSubscriptions.personalQuota')
    expect(vi.getTimerCount()).toBe(0)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(getMySubscriptions).toHaveBeenCalledTimes(source === 'shared usage' ? 2 : 1)
    expect(getResetVote).toHaveBeenCalledTimes(source === 'shared usage' ? 1 : 2)
  })

  it('retries a failed completion refresh and marks completion only after fresh quotas arrive', async () => {
    getMySubscriptions.mockResolvedValueOnce([subscription(9)]).mockRejectedValueOnce(new Error('transient failure')).mockResolvedValue([subscription(0)])
    const wrapper = open()
    await flushPromises()
    const shared = wrapper.findComponent({ name: 'SharedAccountUsage' })
    shared.vm.$emit('reset-completed', 41)
    await flushPromises()
    expect(wrapper.text()).toContain('$9.00 / $10.00')
    expect(showError).toHaveBeenCalledTimes(1)
    shared.vm.$emit('reset-completed', 41)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(999)
    expect(getMySubscriptions).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()
    expect(getMySubscriptions).toHaveBeenCalledTimes(3)
    expect(wrapper.text()).toContain('$0.00 / $10.00')
    shared.vm.$emit('reset-completed', 41)
    await vi.advanceTimersByTimeAsync(120_000)
    expect(getMySubscriptions).toHaveBeenCalledTimes(3)
  })

  it('caps the retry delay without abandoning a pending completion or overlapping requests', async () => {
    getMySubscriptions.mockResolvedValueOnce([subscription(9)]).mockRejectedValue(new Error('temporarily offline'))
    const wrapper = open()
    await flushPromises()
    wrapper.findComponent({ name: 'SharedAccountUsage' }).vm.$emit('reset-completed', 41)
    await flushPromises()
    for (const delay of [1000, 2000, 4000, 8000, 16_000, 30_000, 30_000]) {
      const count = getMySubscriptions.mock.calls.length
      await vi.advanceTimersByTimeAsync(delay - 1)
      expect(getMySubscriptions).toHaveBeenCalledTimes(count)
      await vi.advanceTimersByTimeAsync(1)
      expect(getMySubscriptions).toHaveBeenCalledTimes(count + 1)
    }
    expect(showError).toHaveBeenCalledTimes(1)
    let finish!: (value: unknown) => void
    getMySubscriptions.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    await vi.advanceTimersByTimeAsync(30_000)
    const count = getMySubscriptions.mock.calls.length
    await vi.advanceTimersByTimeAsync(120_000)
    expect(getMySubscriptions).toHaveBeenCalledTimes(count)
    finish([subscription(0)])
    await flushPromises()
    expect(wrapper.text()).toContain('$0.00 / $10.00')
    await vi.advanceTimersByTimeAsync(120_000)
    expect(getMySubscriptions).toHaveBeenCalledTimes(count)
  })

  it('cancels a scheduled completion retry on unmount', async () => {
    getMySubscriptions.mockResolvedValueOnce([subscription(9)]).mockRejectedValue(new Error('transient failure'))
    const wrapper = open()
    await flushPromises()
    wrapper.findComponent({ name: 'SharedAccountUsage' }).vm.$emit('reset-completed', 41)
    await flushPromises()
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(120_000)
    expect(getMySubscriptions).toHaveBeenCalledTimes(2)
  })

  it('aborts an in-flight completion refresh and ignores its late error on unmount', async () => {
    getMySubscriptions.mockResolvedValueOnce([subscription(9)])
    let fail!: (reason: unknown) => void
    getMySubscriptions.mockImplementationOnce(() => new Promise((_resolve, reject) => { fail = reject }))
    const wrapper = open()
    await flushPromises()
    wrapper.findComponent({ name: 'SharedAccountUsage' }).vm.$emit('reset-completed', 41)
    await flushPromises()
    const signal = getMySubscriptions.mock.calls[1]![0]?.signal as AbortSignal | undefined
    expect(signal).toBeInstanceOf(AbortSignal)
    wrapper.unmount()
    expect(signal?.aborted).toBe(true)
    fail(new Error('request cancelled'))
    await flushPromises()
    await vi.advanceTimersByTimeAsync(120_000)
    expect(getMySubscriptions).toHaveBeenCalledTimes(2)
    expect(showError).not.toHaveBeenCalled()
  })

  it('refreshes again for a different completion arriving during an older quota read', async () => {
    getMySubscriptions.mockResolvedValueOnce([subscription(9)])
    let finish!: (value: unknown) => void
    getMySubscriptions.mockImplementationOnce(() => new Promise(resolve => { finish = resolve })).mockResolvedValue([subscription(0)])
    const wrapper = open()
    await flushPromises()
    const shared = wrapper.findComponent({ name: 'SharedAccountUsage' })
    shared.vm.$emit('reset-completed', 41)
    shared.vm.$emit('reset-completed', 42)
    await flushPromises()
    expect(getMySubscriptions).toHaveBeenCalledTimes(2)
    finish([subscription(3)])
    await flushPromises()
    await vi.advanceTimersByTimeAsync(0)
    await flushPromises()
    expect(getMySubscriptions).toHaveBeenCalledTimes(3)
    expect(wrapper.text()).toContain('$0.00 / $10.00')
    shared.vm.$emit('reset-completed', 42)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(getMySubscriptions).toHaveBeenCalledTimes(3)
  })

  it('refreshes stale initial quotas when the first vote read is already completed without a refresh loop', async () => {
    getMySubscriptions.mockResolvedValueOnce([subscription(9)]).mockResolvedValue([subscription(0)])
    getResetVote.mockResolvedValue({ required_count: 4, member_count: 4, can_create: false, blocked_reason: null, proposal: {
      id: 41, status: 'completed', agreed_count: 4, required_count: 4, my_vote: true, can_agree: false,
      expires_at: '2099-01-01T00:00:00Z', reason: null
    } })
    const wrapper = openWithPanels()
    await flushPromises()
    expect(getMySubscriptions).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('$0.00 / $10.00')
    await vi.advanceTimersByTimeAsync(30_000)
    expect(getMySubscriptions).toHaveBeenCalledTimes(2)
    expect(getSharedAccountUsage).toHaveBeenCalledTimes(2)
    expect(getResetVote).toHaveBeenCalledTimes(4)
  })

  it('refreshes all quotas and shared displays once per completed proposal without unmounting panels', async () => {
    getMySubscriptions.mockResolvedValue([subscription(2), { ...subscription(2), id: 2 }])
    const wrapper = open()
    await flushPromises()
    const sections = wrapper.findAllComponents({ name: 'SharedAccountUsage' })
    let finish!: (value: unknown) => void
    getMySubscriptions.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    sections[0]!.vm.$emit('reset-completed', 41)
    sections[1]!.vm.$emit('reset-completed', 41)
    await flushPromises()
    expect(getMySubscriptions).toHaveBeenCalledTimes(2)
    expect(wrapper.findComponent({ name: 'SharedAccountUsage' }).element).toBe(sections[0]!.element)
    for (const section of sections) expect(section.props('refreshKey')).toBe(1)
    finish([subscription(0), { ...subscription(0), id: 2 }])
    await flushPromises()
    expect(wrapper.text()).toContain('$0.00 / $10.00')
    expect(wrapper.text()).not.toContain('$2.00 / $10.00')
  })

  it('keeps individual quotas and mounts shared usage only for active OpenAI subscriptions', async () => {
    getMySubscriptions.mockResolvedValue([
      subscription(2),
      { ...subscription(2), id: 2, status: 'expired' },
      { ...subscription(2), id: 3, group: { platform: 'anthropic' } },
      { ...subscription(2), id: 4, expires_at: '2020-01-01T00:00:00Z' }
    ])
    const wrapper = open()
    await flushPromises()
    const sections = wrapper.findAllComponents({ name: 'SharedAccountUsage' })
    expect(sections).toHaveLength(1)
    expect(sections[0]!.props('subscriptionId')).toBe(1)
    expect(wrapper.text()).toContain('$2.00 / $10.00')
    expect(wrapper.text()).toContain('userSubscriptions.personalQuota')
  })
})
