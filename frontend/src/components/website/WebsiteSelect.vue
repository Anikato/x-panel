<template>
  <el-select v-model="selected" filterable :loading="loading" :placeholder="placeholder">
    <el-option v-for="site in sites" :key="site.id" :value="site.id" :label="websiteLabel(site)" />
  </el-select>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import type { Website } from '@/api/interface'
import { searchWebsite, websiteLabel } from '@/api/modules/website'

withDefaults(defineProps<{ placeholder?: string }>(), { placeholder: '选择备份站点' })
const selected = defineModel<number>()
const sites = ref<Website[]>([])
const loading = ref(false)

onMounted(async () => {
  loading.value = true
  try {
    const result: Website[] = []
    for (let page = 1; ; page++) {
      const { data } = await searchWebsite({ page, pageSize: 100 })
      const items = data.items || []
      result.push(...items)
      if (!items.length || result.length >= data.total) break
    }
    sites.value = result
  } finally {
    loading.value = false
  }
})
</script>
