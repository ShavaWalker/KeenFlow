'use strict'
let dismissedSwitch = '',
  decisionSent = false
function trialDialog(action) {
  const from = state.active,
    prior = names[from],
    next = names[action]
  const body = from
    ? `<div class="switchPath">${icon('shield-check', 21)} ${prior} ${icon('arrow-right')} ${next}</div>
 <p>Панель проверит конфигурации обоих ядер. Перед переходом на Mihomo она отдельно проверит HTTPS через каждый сервер, сохраняя Xray запущенным.</p>
 <p>Если проверка не пройдёт, переключение отменится. При смене ядра соединение может кратковременно прерваться.</p>
 <p>После запуска ${next} у вас будет <b>90 секунд</b>. Откройте сайт, который работает через прокси, и подтвердите доступ в панели.</p>
 <p>Если подтверждения не будет или процесс остановится, KeenFlow попробует вернуть ${prior}. Таймер работает на роутере и при закрытой вкладке.</p>`
    : `<p>Сейчас оба ядра остановлены. KeenFlow проверит конфигурацию ${next}, выберет это ядро и проверит запуск. Автоматический возврат недоступен, так как нет работающего ядра.</p>`
  dialog(
    (from ? 'Переключиться на ' : 'Запустить ') + next + '?',
    `<div class="guardIntro">${body}${state.demo ? '<small>Демо-режим. Сеть и службы роутера не изменятся.</small>' : ''}
 ${state.demo && from ? '<label class="checkRow"><input type="checkbox" id="simulateStart">Имитировать ошибку запуска</label>' : ''}</div>`,
    from ? 'Пробное переключение' : 'Запустить ' + next,
    async () => {
      const job = await api('service', {
        action,
        source: from,
        name: $('simulateStart')?.checked ? 'simulate' : '',
      })
      state.switch = job
      drawSwitch()
      await refresh(true)
    },
  )
}
function drawSwitch() {
  const v = state?.switch,
    host = $('guard')
  if (!v?.ID || v.ID === dismissedSwitch) {
    host.hidden = true
    host.replaceChildren()
    return
  }
  const trial = v.Phase === 'trial',
    failed = ['error', 'retry'].includes(v.Phase)
  if (host.dataset.stamp !== v.ID + '-' + v.Phase) {
    host.dataset.stamp = v.ID + '-' + v.Phase
    const title = {
      checking: 'Проверка перед запуском',
      starting: 'Запуск ' + names[v.To],
      trial: 'До возврата на ' + names[v.From],
      finishing: 'Подтверждение',
      restoring: 'Возврат на ' + names[v.From],
      returned: 'Возврат выполнен',
      retry: 'Нужна проверка',
      error: 'Не удалось переключить ядро',
      done: 'Ядро запущено',
    }[v.Phase]
    let actions = ''
    if (trial)
      actions =
        btn('switchChoice:back', 'rotate-ccw', 'Вернуть ' + names[v.From], 'small') +
        btn('switchChoice:keep', 'check', 'Связь работает · оставить ' + names[v.To], 'primary small')
    else if (v.Phase === 'retry')
      actions =
        btn('diagnose', 'activity', 'Диагностика', 'small') +
        btn('switchChoice:retry', 'rotate-ccw', 'Повторить возврат', 'primary small')
    else if (!v.Busy)
      actions =
        (failed ? btn('diagnose', 'activity', 'Диагностика', 'small') : '') +
        ib('switchChoice:hide', 'x', 'Скрыть уведомление')
    host.innerHTML = `<div class="switchBox ${failed ? 'bad' : trial ? 'trial' : v.Busy ? 'working' : 'finished'}">
   <div class="guardGlyph">${icon(failed ? 'shield-alert' : trial ? 'timer' : v.Busy ? 'refresh-cw' : 'shield-check', 23)}</div>
   <div class="switchMessage"><b>${esc(title)} <span id="secondsLeft"></span></b><small>${esc(v.Message)}</small></div>
   <div class="actions">${actions}</div></div>`
  }
  host.hidden = false
  if (trial) $('secondsLeft').textContent = v.Remaining + ' с'
  for (const el of document.querySelectorAll('button[data-action^="service:"]'))
    el.disabled = v.Busy || v.Phase === 'retry' || !state.service || state.active === 'both'
}
async function decideCore(action) {
  if (decisionSent) return
  if (action === 'hide') {
    dismissedSwitch = state.switch.ID
    drawSwitch()
    return
  }
  decisionSent = true
  try {
    state.switch = await api('switchDecision', { id: state.switch.ID, action })
    drawSwitch()
  } finally {
    decisionSent = false
    await refresh(true)
  }
}
async function diagnostics() {
  dialog(
    'Диагностика XKeen',
    '<p class="hint" id="diagResult">Проверяем файлы, команды и конфигурации. Служба продолжает работать.</p>',
  )
  const el = $('diagResult')
  try {
    const result = await api('diagnose')
    const rows = [
      ['Процесс', names[result.active] || 'Оба ядра остановлены'],
      ['Автозапуск', result.selector],
      ['XKeen', result.xkeen ? 'Установлен' : 'Не найден'],
      ['yq для Mihomo', result.yq ? 'Установлен' : 'Не найден'],
      ['Xray', result.xray],
      ['Mihomo', result.mihomo],
    ]
    el.innerHTML =
      rows
        .map(
          ([key, value]) => `<span class="diagRow"><b>${esc(key)}</b><span>${esc(value)}</span></span>`,
        )
        .join('') +
      (state.trial
          ? '<small>Проверены файлы и синтаксис копий. Команды XKeen и ядер не выполнялись.</small>'
          : '<small>Проверка не останавливает ядра. Она не подтверждает доступ к сайтам через прокси.</small>')
  } catch (e) {
    el.textContent = e.message
  }
}
document.addEventListener('visibilitychange', () => {
  if (!document.hidden && logged) refresh()
})
