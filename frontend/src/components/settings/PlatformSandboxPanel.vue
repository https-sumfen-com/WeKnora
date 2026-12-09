<script setup lang="ts">
import { onMounted, reactive, shallowRef } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { getPlatformSandboxDefault, publishPlatformSandboxDefault } from '@/api/system'
import SettingDrawer from '@/components/settings/SettingDrawer.vue'

const emit = defineEmits<{ saved: [] }>()
const visible = shallowRef(false)
const saving = shallowRef(false)
const loading = shallowRef(false)
const enabled = shallowRef(false)
const loadError = shallowRef('')
const form = reactive({ image: '', host: '', tls: '', enabled: false })

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const { data } = await getPlatformSandboxDefault()
    enabled.value = data?.config.platform_default_enabled === true
    Object.assign(form, {
      image: data?.config.docker?.image || '', host: data?.config.docker?.host || '',
      tls: data?.config.docker?.tls_cert_path || '', enabled: enabled.value,
    })
  } catch (error) {
    loadError.value = error instanceof Error ? error.message : '加载平台默认沙箱失败'
  } finally { loading.value = false }
}

async function save() {
  if (!form.image.trim() || !form.host.trim() || !form.tls.trim()) {
    MessagePlugin.warning('请填写固定镜像摘要、Docker 地址和 mTLS 证书目录')
    return
  }
  saving.value = true
  try {
    await publishPlatformSandboxDefault(form.enabled, {
      sandbox_type: 'docker', allocation_mode: 'session', allow_private_endpoints: true,
      default_timeout_sec: 60,
      docker: { image: form.image.trim(), host: form.host.trim(), tls_cert_path: form.tls.trim(),
        network_mode: 'none', cpu_limit: 2, memory_limit_mb: 2048, pids_limit: 512, idle_ttl_seconds: 900 },
    })
    visible.value = false
    await load()
    emit('saved')
    MessagePlugin.success('平台默认沙箱已发布；已运行的会话保持原配置')
  } catch (error) {
    MessagePlugin.error(error instanceof Error ? error.message : '发布失败')
  } finally { saving.value = false }
}

onMounted(load)
</script>

<template>
  <div class="platform-sandbox-panel">
    <div>
      <h3 class="platform-sandbox-panel__title">平台默认沙箱 <t-tag size="small">{{ enabled ? '已启用' : '未启用' }}</t-tag></h3>
      <p class="platform-sandbox-panel__description">平台统一配置，用户无需设置；不同用户、不同会话独立运行。仅系统管理员可发布。</p>
      <p v-if="loadError" role="alert">{{ loadError }}</p>
    </div>
    <t-button variant="outline" :loading="loading" :disabled="!!loadError" @click="visible = true">配置平台默认</t-button>
  </div>
  <SettingDrawer v-model:visible="visible" title="平台默认沙箱" description="发布新配置仅影响后续分配，运行中的会话不会被切换。" width="560px" :resizable="false" :confirm-loading="saving" :cancel-disabled="saving" :confirm-disabled="saving" @confirm="save">
    <t-form label-align="top">
      <t-form-item label="全平台默认启用"><t-switch v-model="form.enabled" /></t-form-item>
      <t-form-item label="固定镜像摘要（必须包含 @sha256:）"><t-input v-model="form.image" /></t-form-item>
      <t-form-item label="独立 Rootless Docker 地址"><t-input v-model="form.host" placeholder="tcp://172.16.1.132:2376" /></t-form-item>
      <t-form-item label="应用内 mTLS 证书目录"><t-input v-model="form.tls" /></t-form-item>
    </t-form>
    <t-alert theme="info" message="隔离策略固定，不可放宽" description="每会话独立容器，2 CPU / 2 GiB / 512 进程；只读镜像、有界临时文件系统、无外部网络和主机挂载。平台最多 6 个、每用户最多 2 个活跃沙箱；达到上限明确提示，不中断其他用户。" />
    <p class="platform-sandbox-panel__description">此处只提供统一运行环境，不会自动安装技能或连接器。用户需在市场安装到个人账户后使用；临时运行目录不作为持久存储，生成结果由会话产物功能保存。</p>
  </SettingDrawer>
</template>

<style scoped>
.platform-sandbox-panel { display: flex; align-items: center; justify-content: space-between; gap: 20px; margin-bottom: 20px; padding: 16px; border: 1px solid var(--td-component-border); border-radius: var(--td-radius-medium); }
.platform-sandbox-panel__title { margin: 0 0 8px; font-size: 16px; }
.platform-sandbox-panel__description { margin: 8px 0; color: var(--td-text-color-secondary); font-size: 13px; line-height: 1.6; }
</style>
