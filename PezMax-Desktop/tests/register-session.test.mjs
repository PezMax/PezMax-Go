import assert from 'node:assert/strict'
import test from 'node:test'
import { emptyMessage, mountPage } from './helpers/sfc-test-utils.mjs'

async function mountRegistration(t, register) {
  const calls = []
  let issuedToken
  const page = await mountPage('views/register.vue', {
    'vue-router': { useRouter: () => ({ replace: async (route) => calls.push(route) }) },
    'element-plus': { ElMessage: emptyMessage },
    '@/api/login': { getCodeImg: async () => ({ data: { captchaEnabled: false } }), register },
    '@/store/modules/user': {
      default: () => ({
        acceptSession(token) {
          if (!token) throw new Error('缺少会话凭证')
          issuedToken = token
        }
      })
    },
    '@/settings': { default: {} },
    '@/constants/ptmjAuth': { PTMJ_AUTH_ROUTES: { login: '/login' } },
    '@/assets/images/default_avatar.jpg': { default: '/default-avatar.jpg' }
  })
  t.after(page.dispose)
  return { ...page, calls, getIssuedToken: () => issuedToken }
}

test('注册成功采用现有会话并直接进入首页', async (t) => {
  let autoLogin
  const page = await mountRegistration(t, async (payload) => {
    autoLogin = payload.autoLogin
    return { data: { userId: 12, token: 'test-registration-session' } }
  })

  await page.bindings.doRegister()

  assert.equal(autoLogin, true)
  assert.equal(page.getIssuedToken(), 'test-registration-session')
  assert.deepEqual(page.calls, ['/'])
})

test('账号已创建但没有会话时不跳转或重复注册', async (t) => {
  let submitted = 0
  const page = await mountRegistration(t, async () => {
    submitted++
    return { data: { userId: 12 } }
  })

  await page.bindings.doRegister()
  await page.bindings.doRegister()

  assert.equal(submitted, 1)
  assert.equal(page.bindings.registered.value, true)
  assert.equal(page.bindings.loading.value, false)
  assert.deepEqual(page.calls, [])
})
