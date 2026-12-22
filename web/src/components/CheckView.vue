<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { Archive, CircleAlert, CloudOff, Info, Replace } from 'lucide-vue-next'
import CheckIdentity from './CheckIdentity.vue'
import GemCard from './GemCard.vue'
import PageHeader from './PageHeader.vue'
import {
  api,
  ApiError,
  type CheckedNumber,
  type GemCheck,
  type GemSource,
} from '../api'
import { locale, t } from '../i18n'

// One listing, rated given its link. The link is pasted, or comes with the
// address: /check?url=…, or the listing's own path (/msg/lv/…), so swapping
// the site's domain for this one in a link opens it here.
const url = ref('')
// The car's VIN or plate, if the reader has it: it decides the generation.
// Never put in the address, unlike the link.
const number = ref('')
const checkedNumber = ref('') // the one result goes by
const loading = ref(false)
const error = ref('')
const result = ref<GemCheck | CheckedNumber | null>(null)
const identified = computed(() =>
  result.value && 'registers' in result.value ? result.value : null,
)
const sources = ref<GemSource[]>([])

const site = computed(() => result.value?.source ?? '')
const spec = computed(
  () =>
    sources.value
      .find((s) => s.id === result.value?.source)
      ?.categories.find((c) => c.id === result.value?.category)?.spec ?? {
      fields: [],
      sorts: [],
    },
)

// What to know before trusting the verdict, the most important first.
const notes = computed(() => {
  const r = result.value
  if (!r) return []
  const out: { id: string; icon: typeof Info; text: string; warn: boolean }[] =
    []
  if (!r.live)
    out.push({
      id: 'stored',
      icon: CloudOff,
      text: t('check.stored', { site: r.source }),
      warn: true,
    })
  if (r.status === 'archived')
    out.push({
      id: 'archived',
      icon: Archive,
      text: t('check.archived'),
      warn: true,
    })
  if (r.status === 'gone')
    out.push({
      id: 'gone',
      icon: Archive,
      text: r.gem ? t('check.goneStored') : t('check.gone'),
      warn: true,
    })
  if (r.replaced)
    out.push({
      id: 'replaced',
      icon: Replace,
      text: t('check.replaced', {
        title: r.replaced.title,
        price: r.replaced.price,
      }),
      warn: true,
    })
  if (r.gem && !r.rated)
    out.push({
      id: 'unrated',
      icon: Info,
      text: r.forSale ? t('check.unrated') : t('check.notForSale'),
      warn: false,
    })
  return out
})

let seq = 0
// keep: the same listing again (in another language), so a failure leaves
// what is shown.
async function check({ keep = false } = {}) {
  const link = keep ? result.value?.url : url.value.trim()
  if (!link) return
  // Another listing: the number still there is the last car's.
  if (
    !keep &&
    result.value &&
    link !== result.value.url &&
    number.value.trim() === checkedNumber.value
  )
    number.value = ''
  const num = keep ? checkedNumber.value : number.value.trim()
  const n = ++seq
  const lang = locale.value
  loading.value = true
  error.value = ''
  try {
    const [found, all] = await Promise.all([
      num ? api.checkNumber(link, num) : api.checkGem(link),
      sources.value.length ? sources.value : api.gemSources(),
    ])
    if (n !== seq) return // another link was checked, or the page left
    sources.value = all
    result.value = found
    checkedNumber.value = num
    if (!keep) {
      url.value = found.url
      const params = new URLSearchParams({ url: found.url })
      history.replaceState(null, '', `/check?${params}`)
    }
    // The language changed while this was on its way.
    if (locale.value !== lang) check({ keep: true })
  } catch (reason) {
    if (n !== seq || keep) return
    result.value = null
    const status = reason instanceof ApiError ? reason.status : 0
    error.value =
      status === 400 || status === 422
        ? t('check.notAd')
        : status === 429
          ? t('check.wait')
          : status === 502
            ? t('check.unreachable')
            : t('check.failed')
  } finally {
    if (n === seq) loading.value = false
  }
}

// A pasted link is checked at once.
function pasted(event: ClipboardEvent) {
  const link = event.clipboardData?.getData('text').trim()
  if (!link || !/^(https?:\/\/)?[\w.]*ss\.(com|lv)\//i.test(link)) return
  event.preventDefault()
  url.value = link
  check()
}

// The verdict comes in the reader's language: another one asks again.
// While one is on its way, its answer is asked for again then.
watch(locale, () => {
  if (result.value && !loading.value) check({ keep: true })
})
onUnmounted(() => seq++)

onMounted(() => {
  url.value = location.pathname.startsWith('/msg/')
    ? `https://www.ss.com${location.pathname}`
    : (new URLSearchParams(location.search).get('url') ?? '')
  check()
})
</script>

<template>
  <section>
    <PageHeader :title="t('check.title')" :description="t('check.lead')" />

    <form class="flex flex-wrap gap-2" @submit.prevent="check()">
      <input
        v-model="url"
        type="text"
        inputmode="url"
        autocomplete="off"
        spellcheck="false"
        maxlength="500"
        class="field min-w-0 flex-1 basis-72"
        :placeholder="t('check.placeholder')"
        :aria-label="t('check.placeholder')"
        @paste="pasted"
        @focus="($event.target as HTMLInputElement).select()"
      />
      <input
        v-model="number"
        type="text"
        autocomplete="off"
        autocapitalize="characters"
        spellcheck="false"
        maxlength="40"
        class="field min-w-0 flex-1 basis-52 sm:max-w-64"
        :placeholder="t('check.number')"
        :aria-label="t('check.number')"
      />
      <button class="btn-primary" :disabled="loading || !url.trim()">
        {{ loading ? t('check.checking') : t('check.check') }}
      </button>
    </form>

    <div class="mt-6" aria-live="polite" :aria-busy="loading">
      <div v-if="error" role="alert" class="message-bar-danger">
        <CircleAlert :size="16" class="mt-0.5 shrink-0 text-danger-600" />{{
          error
        }}
      </div>

      <div v-else-if="loading && !result" class="card flex gap-4 p-4">
        <div class="skeleton h-15 w-20 rounded-md" />
        <div class="flex-1">
          <div class="skeleton h-4 w-56 max-w-full" />
          <div class="skeleton mt-2 h-3 w-40" />
          <div class="skeleton mt-4 h-8 w-72 max-w-full" />
        </div>
      </div>

      <div
        v-else-if="result"
        class="space-y-3 transition-opacity"
        :class="{ 'opacity-60': loading }"
      >
        <div
          v-for="n in notes"
          :key="n.id"
          :class="n.warn ? 'message-bar-warning' : 'message-bar-info'"
        >
          <component
            :is="n.icon"
            :size="16"
            class="mt-0.5 shrink-0"
            :class="n.warn ? 'text-warning-600' : 'text-brand-600'"
          />{{ n.text }}
        </div>
        <CheckIdentity
          v-if="checkedNumber"
          :key="`${result.url} ${checkedNumber}`"
          :number="checkedNumber"
          :checked="identified"
        />
        <ul v-if="result.gem">
          <GemCard
            :key="`${result.url} ${result.gem.externalId}`"
            :gem="result.gem"
            :spec="spec"
            :rated="result.rated"
            expanded
          />
        </ul>
        <CheckIdentity v-if="!checkedNumber" number="" :checked="null" />
        <p v-if="result.live && result.gem" class="text-xs text-gray-500">
          {{ t('check.source', { site }) }}
        </p>
      </div>

      <p v-else class="text-small text-gray-500">{{ t('check.hint') }}</p>
    </div>
  </section>
</template>
