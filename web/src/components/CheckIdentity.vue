<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  CircleAlert,
  ExternalLink,
  Fingerprint,
  TriangleAlert,
} from 'lucide-vue-next'
import { api, ApiError, type CheckedNumber, type VehicleReport } from '../api'
import { formatDate, t, tKey } from '../i18n'
import { alertLang } from '../state'
import { toast, toastError } from '../toast'

// What the VIN or plate typed next to a listing says of its car, the foreign
// registers that can be asked for it, and the sites to look further on. The
// number stays in memory: it is in no address, and nothing here sends it
// anywhere before someone presses a button that says where to.
const props = defineProps<{
  number: string // as typed when it was checked; '' = none
  checked: CheckedNumber | null
}>()

const id = computed(() => props.checked?.identity)
const mileageKm = computed(() => {
  const v = props.checked?.gem?.attrs.mileage_km
  return typeof v === 'number' ? v : 0
})

const title = computed(() => {
  const i = id.value
  if (!i) return ''
  if (i.problem)
    return tKey(`check.id.problems.${i.problem}`, t('check.id.problem'))
  if (i.kind === 'plate')
    return i.country === 'LV'
      ? t('check.id.plateLv')
      : i.country === 'NL'
        ? t('check.id.plateNl')
        : t('check.id.plate')
  if (!i.make) return t('check.id.unknownMaker')
  return [
    [i.make, i.model, i.generation].filter(Boolean).join(' '),
    i.year ? t('check.id.year', { year: String(i.year) }) : '',
  ]
    .filter(Boolean)
    .join(', ')
})
const conflicts = computed(() =>
  (id.value?.conflicts ?? []).map((c) =>
    tKey(`check.id.conflicts.${c}`, t('check.id.conflict')),
  ),
)

// Another car's VIN says nothing of this one.
const decides = computed(
  () =>
    !!id.value?.generation &&
    !id.value.conflicts.some((c) => c === 'make' || c === 'model'),
)

const registers = computed(() => props.checked?.registers ?? [])
const registerName = (source: string) =>
  tKey(`check.registers.${source}`, source)
const names = computed(() => registers.value.map(registerName).join(', '))

const loading = ref(false)
const error = ref('')
const reports = ref<VehicleReport[]>([])

async function lookUp() {
  loading.value = true
  error.value = ''
  try {
    reports.value = (
      await api.vehicleHistory(props.number, mileageKm.value)
    ).reports
  } catch (reason) {
    const status = reason instanceof ApiError ? reason.status : 0
    error.value =
      status === 429
        ? t('check.history.limit')
        : status === 409
          ? t('check.history.busy')
          : status === 401
            ? t('check.history.signIn')
            : t('check.history.failed')
  } finally {
    loading.value = false
  }
}

const day = (date: string) => formatDate(date, { dateStyle: 'medium' })

// The sites are only opened: signing in and searching there is up to the
// reader. The number goes along on the clipboard, not in the address.
const sites = [
  { id: 'csdd', name: 'CSDD', url: 'https://e.csdd.lv/' },
  {
    id: 'carvertical',
    name: 'carVertical',
    url: 'https://www.carvertical.com/lv',
  },
  { id: 'tjekbil', name: 'Tjekbil', url: 'https://www.tjekbil.dk/' },
]
async function copy() {
  if (!props.number) return
  try {
    await navigator.clipboard.writeText(props.number)
    toast(t('check.sites.copied', { number: props.number }))
  } catch {
    toastError(t('check.sites.copyFailed'))
  }
}
</script>

<template>
  <section class="card space-y-3 p-4 text-sm" :aria-label="t('check.id.title')">
    <div v-if="id" class="flex items-start gap-2.5">
      <Fingerprint :size="16" class="mt-0.5 shrink-0 text-gray-500" />
      <div class="min-w-0">
        <p class="font-medium text-gray-900">{{ title }}</p>
        <p v-if="id.kind === 'vin' && id.make" class="text-xs text-gray-500">
          {{ t('check.id.decoded') }}
          <template v-if="decides">{{ t('check.id.decides') }}</template>
        </p>
      </div>
    </div>
    <div v-for="c in conflicts" :key="c" class="message-bar-warning">
      <TriangleAlert :size="16" class="mt-0.5 shrink-0 text-warning-600" />{{
        c
      }}
    </div>

    <div v-if="registers.length" aria-live="polite" :aria-busy="loading">
      <p v-if="alertLang === null" class="text-small text-gray-500">
        {{ t('check.history.signIn') }}
      </p>
      <div
        v-else-if="!reports.length"
        class="flex flex-wrap items-center gap-x-3 gap-y-2"
      >
        <button class="btn-secondary" :disabled="loading" @click="lookUp">
          {{ loading ? t('check.history.asking') : t('check.history.ask') }}
        </button>
        <span class="text-xs text-gray-500">{{
          t('check.history.sends', { names })
        }}</span>
      </div>
      <div v-if="error" role="alert" class="message-bar-danger mt-2">
        <CircleAlert :size="16" class="mt-0.5 shrink-0 text-danger-600" />{{
          error
        }}
      </div>

      <div v-for="r in reports" :key="r.source" class="space-y-2">
        <h3 class="font-medium text-gray-900">
          {{ registerName(r.source) }}
          <span class="text-xs font-normal text-gray-500">{{
            t('check.history.asked', { date: day(r.asked) })
          }}</span>
        </h3>
        <p v-if="r.status === 'not_found'" class="text-gray-700">
          {{ t('check.history.notFound') }}
        </p>
        <p v-else-if="r.status === 'unavailable'" class="text-gray-700">
          {{ t('check.history.unavailable') }}
          <button class="text-brand-600 hover:underline" @click="lookUp">
            {{ t('check.history.again') }}
          </button>
        </p>
        <template v-else>
          <p class="text-gray-700">
            {{ r.vehicle
            }}<template v-if="r.registered"
              >{{ r.vehicle ? ', ' : ''
              }}{{
                t('check.history.registered', { date: day(r.registered) })
              }}</template
            >
          </p>
          <div
            v-if="r.readings.some((x) => x.higher)"
            class="message-bar-warning"
          >
            <TriangleAlert
              :size="16"
              class="mt-0.5 shrink-0 text-warning-600"
            />{{ t('check.history.higher', { km: mileageKm }) }}
          </div>
          <div v-if="r.odometer === 'illogical'" class="message-bar-warning">
            <TriangleAlert
              :size="16"
              class="mt-0.5 shrink-0 text-warning-600"
            />{{ t('check.history.illogical') }}
          </div>
          <table v-if="r.readings.length" class="tabular-nums">
            <thead class="sr-only">
              <tr>
                <th>{{ t('check.history.date') }}</th>
                <th>{{ t('check.history.mileage') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(x, i) in r.readings" :key="i">
                <td class="pr-6 text-gray-500">
                  {{ x.date ? day(x.date) : '–' }}
                </td>
                <td
                  class="text-right"
                  :class="
                    x.higher ? 'font-medium text-warning-600' : 'text-gray-900'
                  "
                >
                  {{ t('check.history.km', { km: x.km }) }}
                </td>
              </tr>
            </tbody>
          </table>
          <p v-else-if="r.odometer" class="text-gray-700">
            <template v-if="r.odometer !== 'illogical'"
              >{{
                r.odometer === 'logical'
                  ? t('check.history.logical')
                  : t('check.history.noVerdict')
              }}
            </template>
            <template v-if="r.odometerYear"
              >{{
                t('check.history.lastYear', { year: String(r.odometerYear) })
              }}
            </template>
            {{ t('check.history.noFigures') }}
          </p>
          <p v-else class="text-gray-700">
            {{ t('check.history.noReadings') }}
          </p>
        </template>
      </div>
    </div>
    <p v-else-if="id?.kind === 'vin'" class="text-small text-gray-500">
      {{ t('check.history.noRegister') }}
    </p>

    <div class="flex flex-wrap items-center gap-2">
      <a
        v-for="s in sites"
        :key="s.id"
        class="btn-secondary"
        :href="s.url"
        target="_blank"
        rel="noopener noreferrer"
        @click="copy"
        >{{ s.name }}<ExternalLink :size="14"
      /></a>
      <span class="text-xs text-gray-500">{{
        number ? t('check.sites.hint') : t('check.sites.hintEmpty')
      }}</span>
    </div>
  </section>
</template>
