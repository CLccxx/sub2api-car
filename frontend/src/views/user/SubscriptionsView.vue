<template>
  <AppLayout>
    <div class="space-y-6">
      <!-- Loading State -->
      <div v-if="loading" class="flex justify-center py-12">
        <div
          class="h-8 w-8 animate-spin rounded-full border-2 border-primary-500 border-t-transparent"
        ></div>
      </div>

      <!-- Empty State -->
      <div v-else-if="subscriptions.length === 0" class="card p-12 text-center">
        <div
          class="mx-auto mb-4 flex h-16 w-16 items-center justify-center rounded-full bg-gray-100 dark:bg-dark-700"
        >
          <Icon name="creditCard" size="xl" class="text-gray-400" />
        </div>
        <h3 class="mb-2 text-lg font-semibold text-gray-900 dark:text-white">
          {{ t('userSubscriptions.noActiveSubscriptions') }}
        </h3>
        <p class="text-gray-500 dark:text-dark-400">
          {{ t('userSubscriptions.noActiveSubscriptionsDesc') }}
        </p>
      </div>

      <!-- Subscriptions Grid -->
      <div v-else class="grid gap-6 lg:grid-cols-2">
        <div
          v-for="{ subscription, carpool, weeklyLimit, weeklyUsage } in subscriptionCards"
          :key="subscription.id"
          class="overflow-hidden rounded-2xl border bg-white dark:bg-dark-800"
          :class="platformBorderClass(subscription.group?.platform || '')"
        >
          <!-- Header -->
          <div
            class="flex items-center justify-between border-b border-gray-100 p-4 dark:border-dark-700"
          >
            <div class="flex items-center gap-3">
              <div :class="['h-1.5 w-1.5 shrink-0 rounded-full', platformAccentDotClass(subscription.group?.platform || '')]" />
              <div>
                <div class="flex items-center gap-2">
                  <h3 class="font-semibold text-gray-900 dark:text-white">
                    {{ subscription.group?.name || `Group #${subscription.group_id}` }}
                  </h3>
                  <span :class="['rounded-md border px-2 py-0.5 text-[11px] font-medium', platformBadgeClass(subscription.group?.platform || '')]">
                    {{ platformLabel(subscription.group?.platform || '') }}
                  </span>
                </div>
                <p v-if="subscription.group?.description" class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">
                  {{ subscription.group.description }}
                </p>
                <div class="mt-1 flex flex-wrap gap-x-3 gap-y-1 text-[11px] text-gray-400 dark:text-gray-500">
                  <span>{{ t('payment.planCard.rate') }}: ×{{ subscription.group?.rate_multiplier ?? 1 }}</span>
                  <span v-if="subscriptionHasPeakRate(subscription)" class="text-amber-700 dark:text-amber-300">
                    {{ t('payment.planCard.peakRate') }}: {{ subscriptionPeakRateLabel(subscription) }}
                  </span>
                </div>
              </div>
            </div>
            <div class="flex items-center gap-2">
              <span
                :class="[
                  'rounded-full px-2 py-0.5 text-xs font-medium',
                  subscription.status === 'active'
                    ? 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300'
                    : subscription.status === 'expired'
                      ? 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-400'
                      : 'bg-red-100 text-red-700 dark:bg-red-900/40 dark:text-red-300'
                ]"
              >
                {{ t(`userSubscriptions.status.${subscription.status}`) }}
              </span>
              <button
                v-if="subscription.status === 'active'"
                :class="['rounded-lg px-3 py-1.5 text-xs font-semibold text-white transition-colors', platformButtonClass(subscription.group?.platform || '')]"
                @click="router.push({ path: '/purchase', query: { tab: 'subscription', group: String(subscription.group_id) } })"
              >
                {{ t('payment.renewNow') }}
              </button>
            </div>
          </div>

          <!-- Usage Progress -->
          <div class="space-y-4 p-4">
            <!-- Expiration Info -->
            <div v-if="subscription.expires_at" class="flex items-center justify-between text-sm">
              <span class="text-gray-500 dark:text-dark-400">{{
                t('userSubscriptions.expires')
              }}</span>
              <span :class="getExpirationClass(subscription.expires_at)">
                {{ formatExpirationDate(subscription.expires_at) }}
              </span>
            </div>
            <div v-else class="flex items-center justify-between text-sm">
              <span class="text-gray-500 dark:text-dark-400">{{
                t('userSubscriptions.expires')
              }}</span>
              <span class="text-gray-700 dark:text-gray-300">{{
                t('userSubscriptions.noExpiration')
              }}</span>
            </div>

            <h4 v-if="carpool" class="text-sm font-semibold text-gray-900 dark:text-gray-100">{{ t('userSubscriptions.personalQuota') }}</h4>

            <!-- Daily Usage -->
            <div v-if="subscription.group?.daily_limit_usd" class="space-y-2">
              <div class="flex items-center justify-between">
                <span class="text-sm font-medium text-gray-700 dark:text-gray-300">
                  {{ t('userSubscriptions.daily') }}
                </span>
                <span class="text-sm text-gray-500 dark:text-dark-400">
                  ${{ (subscription.daily_usage_usd || 0).toFixed(2) }} / ${{
                    subscription.group.daily_limit_usd.toFixed(2)
                  }}
                </span>
              </div>
              <div class="relative h-2 overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600">
                <div
                  class="absolute inset-y-0 left-0 rounded-full transition-all duration-300"
                  v-bind="progressBar(subscription.daily_usage_usd, subscription.group.daily_limit_usd, carpool)"
                ></div>
              </div>
              <p
                v-if="subscription.daily_window_start"
                class="text-xs text-gray-500 dark:text-dark-400"
              >
                {{ formatDailyUsageWindow(subscription) }}
              </p>
            </div>

            <!-- Weekly Usage -->
            <div v-if="weeklyLimit != null" class="space-y-2">
              <div class="flex items-center justify-between">
                <span class="text-sm font-medium text-gray-700 dark:text-gray-300">
                  {{ t('userSubscriptions.weekly') }}
                </span>
                <span class="text-sm text-gray-500 dark:text-dark-400">
                  ${{ (weeklyUsage || 0).toFixed(2) }} / ${{ weeklyLimit.toFixed(2) }}
                </span>
              </div>
              <div class="relative h-2 overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600">
                <div
                  class="absolute inset-y-0 left-0 rounded-full transition-all duration-300"
                  v-bind="progressBar(weeklyUsage, weeklyLimit, carpool)"
                ></div>
              </div>
              <p
                v-if="subscription.weekly_window_start"
                class="text-xs text-gray-500 dark:text-dark-400"
              >
                {{
                  t('userSubscriptions.resetIn', {
                    time: formatResetTime(subscription.weekly_window_start, 168)
                  })
                }}
              </p>
            </div>

            <!-- Monthly Usage -->
            <div v-if="subscription.group?.monthly_limit_usd" class="space-y-2">
              <div class="flex items-center justify-between">
                <span class="text-sm font-medium text-gray-700 dark:text-gray-300">
                  {{ t('userSubscriptions.monthly') }}
                </span>
                <span class="text-sm text-gray-500 dark:text-dark-400">
                  ${{ (subscription.monthly_usage_usd || 0).toFixed(2) }} / ${{
                    subscription.group.monthly_limit_usd.toFixed(2)
                  }}
                </span>
              </div>
              <div class="relative h-2 overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600">
                <div
                  class="absolute inset-y-0 left-0 rounded-full transition-all duration-300"
                  v-bind="progressBar(subscription.monthly_usage_usd, subscription.group.monthly_limit_usd, carpool)"
                ></div>
              </div>
              <p
                v-if="subscription.monthly_window_start"
                class="text-xs text-gray-500 dark:text-dark-400"
              >
                {{
                  t('userSubscriptions.resetIn', {
                    time: formatResetTime(subscription.monthly_window_start, 720)
                  })
                }}
              </p>
            </div>

            <!-- No limits configured - Unlimited badge -->
            <div
              v-if="
                !subscription.group?.daily_limit_usd &&
                weeklyLimit == null &&
                !subscription.group?.monthly_limit_usd
              "
              class="flex items-center justify-center rounded-xl bg-gradient-to-r from-emerald-50 to-teal-50 py-6 dark:from-emerald-900/20 dark:to-teal-900/20"
            >
              <div class="flex items-center gap-3">
                <span class="text-4xl text-emerald-600 dark:text-emerald-400">∞</span>
                <div>
                  <p class="text-sm font-medium text-emerald-700 dark:text-emerald-300">
                    {{ t('userSubscriptions.unlimited') }}
                  </p>
                  <p class="text-xs text-emerald-600/70 dark:text-emerald-400/70">
                    {{ t('userSubscriptions.unlimitedDesc') }}
                  </p>
                </div>
              </div>
            </div>
          </div>
          <QuotaTradePanel
            v-if="carpool"
            :subscription-id="subscription.id"
            :active="subscription.status === 'active' && (!subscription.expires_at || Date.parse(subscription.expires_at) > Date.now())"
            :refresh-key="sharedRefreshKey"
            :account-estimate="accountEstimates[subscription.id] ?? null"
            @quota-updated="tradeQuotas[subscription.id] = $event"
            @changed="onTradeChanged"
          />
          <SharedAccountUsage
            v-if="carpool && subscription.status === 'active' && subscription.group?.platform === 'openai' && (!subscription.expires_at || Date.parse(subscription.expires_at) > Date.now())"
            :subscription-id="subscription.id"
            :expires-at="subscription.expires_at"
            :refresh-key="sharedRefreshKey"
            @carpool-disabled="disableCarpool(subscription)"
            @reset-completed="onResetCompleted(subscription.id, $event)"
            @estimate-updated="accountEstimates[subscription.id] = $event"
          />
        </div>
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, ref, onMounted, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useAppStore } from '@/stores/app'
import subscriptionsAPI from '@/api/subscriptions'
import type { UserSubscription } from '@/types'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import SharedAccountUsage from '@/components/subscription/SharedAccountUsage.vue'
import QuotaTradePanel from '@/components/subscription/QuotaTradePanel.vue'
import type { QuotaTradeQuota } from '@/types/quotaTrade'
import { useSubscriptionStore } from '@/stores/subscriptions'
import { formatDateTimeToMinute } from '@/utils/format'
import { hasPeakRate, formatPeakRateWindow, serverTimezoneLabel } from '@/utils/peak-rate'
import { platformBorderClass, platformBadgeClass, platformButtonClass, platformLabel } from '@/utils/platformColors'
import {
  getExpirationDateRelation,
  getEffectiveWeeklyLimit,
  getQuotaUsagePercentage,
  getRemainingDurationParts,
  isOneTimeDailyQuota,
  type RemainingDurationParts
} from '@/utils/subscriptionQuota'

function platformAccentDotClass(p: string): string {
  switch (p) {
    case 'anthropic': return 'bg-orange-500'
    case 'openai': return 'bg-emerald-500'
    case 'antigravity': return 'bg-purple-500'
    case 'gemini': return 'bg-blue-500'
    default: return 'bg-gray-400'
  }
}

const { t } = useI18n()
const router = useRouter()
const appStore = useAppStore()

const subscriptions = ref<UserSubscription[]>([])
const accountEstimates = ref<Record<number, number | null>>({})
const loading = ref(true)
const sharedRefreshKey = ref(0)
const completedResetProposals = new Set<number>()
const pendingResetProposals = new Map<number, number>() // proposal ID → subscription ID
const initialRetryDelay = 1000
const maxRetryDelay = 30_000
let retryDelay = initialRetryDelay
let retryTimer: ReturnType<typeof setTimeout> | undefined
let completionRefreshInFlight = false
let completionRefreshErrorShown = false
let subscriptionController: AbortController | null = null
let loadGeneration = 0
let disposed = false

// Keep market snapshots separate so a 403 can restore the original subscription usage.
const tradeQuotas = ref<Record<number, QuotaTradeQuota>>({})
const subscriptionCards = computed(() => subscriptions.value.map(subscription => {
  const carpool = subscription.quota_trading_enabled === true
  const quota = carpool ? tradeQuotas.value[subscription.id] : undefined
  const weeklyLimit = quota
    ? Math.max(0, quota.base_limit_usd + quota.adjustment_usd - quota.frozen_usd)
    : carpool ? getEffectiveWeeklyLimit(subscription) : subscription.group?.weekly_limit_usd || null
  return { subscription, carpool, weeklyLimit, weeklyUsage: quota?.used_usd ?? subscription.weekly_usage_usd }
}))

function disableCarpool(subscription: UserSubscription) {
  subscription.quota_trading_enabled = false
  delete tradeQuotas.value[subscription.id]
  clearInactiveCarpools()
}

function clearInactiveCarpools() {
  const enabled = new Set(subscriptions.value.filter(s => s.quota_trading_enabled === true).map(s => s.id))
  for (const id of Object.keys(accountEstimates.value)) {
    if (!enabled.has(Number(id))) delete accountEstimates.value[Number(id)]
  }
  for (const [proposal, id] of pendingResetProposals) {
    if (!enabled.has(id)) pendingResetProposals.delete(proposal)
  }
  if (!pendingResetProposals.size) {
    clearTimeout(retryTimer)
    retryTimer = undefined
    retryDelay = initialRetryDelay
    completionRefreshErrorShown = false
  }
}

function onTradeChanged() {
  void loadSubscriptions(true)
  // Refresh the header's cached subscription limits after a trade mutation as well.
  void useSubscriptionStore().fetchActiveSubscriptions(true).catch(() => {})
}

function onResetCompleted(subscriptionId: number, proposalId: number) {
  if (disposed || completedResetProposals.has(proposalId) || pendingResetProposals.has(proposalId)) return
  pendingResetProposals.set(proposalId, subscriptionId)
  accountEstimates.value = {}
  sharedRefreshKey.value++
  if (!completionRefreshInFlight && retryTimer === undefined) void refreshCompletedSubscriptions()
}

async function refreshCompletedSubscriptions() {
  if (disposed || completionRefreshInFlight || pendingResetProposals.size === 0) return
  completionRefreshInFlight = true
  // Completions arriving during this read need their own later snapshot.
  const proposals = [...pendingResetProposals.keys()]
  const refreshed = await loadSubscriptions(true)
  completionRefreshInFlight = false
  if (disposed) return
  if (refreshed) {
    for (const id of proposals) {
      pendingResetProposals.delete(id)
      completedResetProposals.add(id)
    }
    retryDelay = initialRetryDelay
    completionRefreshErrorShown = false
  }
  if (pendingResetProposals.size > 0) {
    retryTimer = setTimeout(() => {
      retryTimer = undefined
      void refreshCompletedSubscriptions()
    }, refreshed ? 0 : retryDelay)
    if (!refreshed) retryDelay = Math.min(retryDelay * 2, maxRetryDelay)
  }
}

function subscriptionHasPeakRate(subscription: UserSubscription): boolean {
  return hasPeakRate(subscription.group)
}

function subscriptionPeakRateLabel(subscription: UserSubscription): string {
  return formatPeakRateWindow(subscription.group, serverTimezoneLabel(appStore.cachedPublicSettings?.server_utc_offset))
}

async function loadSubscriptions(background = false): Promise<boolean> {
  if (disposed) return false
  subscriptionController?.abort()
  subscriptionController = new AbortController()
  const signal = subscriptionController.signal
  const request = ++loadGeneration
  try {
    if (!background) loading.value = true
    const result = await subscriptionsAPI.getMySubscriptions({ signal })
    if (request !== loadGeneration || signal.aborted || disposed) return false
    subscriptions.value = result
    tradeQuotas.value = {}
    clearInactiveCarpools()
    return true
  } catch {
    if (request === loadGeneration && !signal.aborted && !disposed && (!background || !completionRefreshErrorShown)) {
      appStore.showError(t('userSubscriptions.failedToLoad'))
      if (background) completionRefreshErrorShown = true
    }
    return false
  } finally {
    if (request === loadGeneration) loading.value = false
  }
}

function progressBar(used: number, limit: number, carpool: boolean) {
  // Ordinary cards only render truthy limits; a frozen carpool limit can be zero.
  const percentage = carpool ? getQuotaUsagePercentage(used, limit) : ((used || 0) / limit) * 100
  return {
    class: percentage >= 90 ? 'bg-red-500' : percentage >= 70 ? 'bg-orange-500' : 'bg-green-500',
    style: { width: `${Math.min(percentage, 100)}%` }
  }
}

function formatExpirationDate(expiresAt: string): string {
  const now = new Date()
  const expires = new Date(expiresAt)
  const diff = expires.getTime() - now.getTime()
  const days = Math.ceil(diff / (1000 * 60 * 60 * 24))
  const relation = getExpirationDateRelation(expires, now)

  if (relation === null) return ''

  if (relation === 'expired') {
    return t('userSubscriptions.status.expired')
  }

  const dateStr = formatDateTimeToMinute(expires)

  if (relation === 'today') {
    return `${dateStr} (${t('common.today')})`
  }
  if (relation === 'tomorrow') {
    return `${dateStr} (${t('common.tomorrow')})`
  }

  return t('userSubscriptions.daysRemaining', { days }) + ` (${dateStr})`
}

function getExpirationClass(expiresAt: string): string {
  const now = new Date()
  const expires = new Date(expiresAt)
  const diff = expires.getTime() - now.getTime()
  const days = Math.ceil(diff / (1000 * 60 * 60 * 24))

  if (diff <= 0) return 'text-red-600 dark:text-red-400 font-medium'
  if (days <= 3) return 'text-red-600 dark:text-red-400'
  if (days <= 7) return 'text-orange-600 dark:text-orange-400'
  return 'text-gray-700 dark:text-gray-300'
}

function formatDurationParts(parts: RemainingDurationParts): string {
  if (parts.days > 0) {
    return `${parts.days}d ${parts.hours}h`
  }

  if (parts.hours > 0) {
    return `${parts.hours}h ${parts.minutes}m`
  }

  return `${parts.minutes}m`
}

function formatDailyUsageWindow(subscription: UserSubscription): string {
  if (isOneTimeDailyQuota(subscription) && subscription.expires_at) {
    const parts = getRemainingDurationParts(subscription.expires_at)
    if (!parts) return t('userSubscriptions.windowNotActive')
    return t('userSubscriptions.quotaEndsIn', { time: formatDurationParts(parts) })
  }

  return t('userSubscriptions.resetIn', {
    time: formatResetTime(subscription.daily_window_start, 24)
  })
}

function formatResetTime(windowStart: string | null, windowHours: number): string {
  if (!windowStart) return t('userSubscriptions.windowNotActive')

  const start = new Date(windowStart)
  const end = new Date(start.getTime() + windowHours * 60 * 60 * 1000)
  const parts = getRemainingDurationParts(end)

  return parts ? formatDurationParts(parts) : t('userSubscriptions.windowNotActive')
}

onMounted(() => {
  loadSubscriptions()
})
onBeforeUnmount(() => {
  disposed = true
  loadGeneration++
  clearTimeout(retryTimer)
  subscriptionController?.abort()
})
</script>
