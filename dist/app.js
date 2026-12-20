const $ = selector => document.querySelector(selector)
const money = value => (value / 100).toLocaleString('ru-RU') + ' ₽'
const scenarios = [
 ['Заявка принята','Скоро начнём сверять товары с каталогами поставщиков. От вас пока ничего не требуется.'],
 ['Подбираем товары','Уточняем цену и срок для последней позиции. Затем предложим согласовать состав заказа. Пока действий не требуется.'],
 ['Предложение готово','Для тройника нет предложения. Проверьте остальные 9 позиций и согласуйте их перед оплатой.'],
 ['Готовим к отгрузке','Оплата получена. Комплектуем 9 согласованных позиций. Сообщим, когда передадим их перевозчику.'],
 ['Заказ отгружен','Все 9 согласованных позиций переданы перевозчику. При получении проверьте количество и комплектность.']
]
let order, filter = 0
const api = document.documentElement.dataset.api
const stage = () => api ? order.stage : $('#stage').selectedIndex
const matched = item => stage() > 0 && item.status === 'matched'
const pendingText = () => stage() >= 2 ? 'Вне предложения' : 'Ждёт подбора'

function render() {
 const state = stage()
 const priced = order.items.filter(matched)
 const total = api ? order.totalKopecks : priced.reduce((sum, item) => sum + item.quantity * item.unitPriceKopecks, 0)
 const paid = api ? order.paymentStatus === 'paid' : state > 2
 const approved = api && state === 2 && order.approved
 const steps = ['Принята','Подбор','Предложение','Сборка','Отгрузка']
 $('#progress').innerHTML = `<small>ОБРАБОТКА ЗАЯВКИ</small><h2>${scenarios[state][0]}</h2><p>${approved ? 'Вы согласовали 9 позиций. Оплата пока не поступила. Учебный счёт оплачивать не нужно.' : scenarios[state][1]}</p>
 <ol>${steps.map((name,i)=>`<li class="${i<state?'done':i===state?'active':''}"><b>${i<state?'✓':i+1}</b>${name}</li>`).join('')}</ol>`
 $('#bill').innerHTML = `<div class="flex">Счёт ${state ? order.invoice.number : ''}<em class="${paid?'paid':''}">${!state?'Не выставлен':paid?'Оплачен':'Не оплачен'}</em></div>
 <h2>${state ? money(total) : 'Ждём цены'}</h2>
 <div>${state===1?'За 9 из 10 позиций. Сумма может измениться.':state?'За 9 позиций без тройника DN160/110.':'Сумма появится после подбора.'}</div>
 ${state?`<a download href="${api ? api + '/invoice' : './' + order.invoice.filename}"><svg width="19" height="19" fill="none" stroke="currentColor" stroke-width="1.7" viewBox="0 0 24 24"><path d="M12 2v13m-5-5 5 5 5-5M4 15v6h16v-6"/></svg>Скачать счёт <span>PDF</span></a><center>Учебный документ · Не для оплаты</center>`:'<p>PDF будет доступен после выставления счёта.</p>'}`
 if(api && state === 2 && !approved){
  const button = document.createElement('button')
  button.textContent = 'Согласовать 9 позиций'
  button.style.cssText = 'background:white;color:#174091;padding:7px 12px;border-radius:8px;align-self:start;margin-bottom:16px'
  button.onclick = () => change({action:'approve'})
  $('#progress ol').before(button)
 }
 $('#filters').innerHTML = ['Все','Подобраны',pendingText()].map((name,i)=>`<button aria-pressed="${filter===i}">${name} <span>${[order.items.length,priced.length,order.items.length-priced.length][i]}</span></button>`).join('')
 $('#filters').querySelectorAll('button').forEach((btn,i)=>btn.onclick=()=>{filter=i;render();$('#filters').children[i].focus()})
 renderRows()
}

function renderRows() {
 const q = $('#query').value.trim().toLowerCase()
 const items = order.items.filter(item => {
  const values = [item.clientName,item.id]
  if(matched(item)) values.push(item.supplierName,item.supplierSku)
  return (!filter || matched(item)===(filter===1)) && values.join(' ').toLowerCase().includes(q)
 })
 $('#rows').innerHTML = items.map(item=>{
  const ready = matched(item)
  return `<article class="row"><div data-label="Ваша заявка"><i>${item.id}</i>${item.clientName}</div>
  <div data-label="Предложение поставщика">${ready ? item.supplierName+'<sub>'+item.supplierSku+'</sub>' : '<em>'+pendingText()+'</em>'}</div>
  <div data-label="Кол-во">${item.quantity} ${item.unit}</div>
  <div data-label="Цена">${ready?money(item.unitPriceKopecks):'—'}</div>
  <div data-label="Сумма">${ready?money(item.lineTotalKopecks):'—'}</div>
  <div data-label="Отгрузка после оплаты">${ready && item.shippingEta ? item.shippingEta.replace(' после оплаты','').replace('-','–'):'—'}</div></article>`
 }).join('') || '<center>Нет подходящих позиций. <button id="reset">Сбросить фильтры</button></center>'
 if($('#reset')) $('#reset').onclick=reset
}
function reset(){filter=0;$('#query').value='';render()}

async function change(command){
 const select = $('#stage')
 select.disabled = true
 const button = $('#progress button')
 if(button) button.disabled = true
 try {
  const response = await fetch(api, {
   method: 'POST', headers: {'Content-Type':'application/json'},
   body: JSON.stringify({...command,revision:order.revision})
  })
  if(response.status === 409 || response.status === 401){
   alert('Заявка изменилась или сессия истекла. Обновим данные.')
   location.reload()
   return
  }
  if(!response.ok) throw Error()
  order = await response.json()
  reset()
 } catch {
  alert('Не удалось подтвердить изменение. Обновите страницу для проверки.')
 } finally {
  select.selectedIndex = order.stage
  select.disabled = false
  if(button) button.disabled = false
 }
}

async function start(){
 const response = await fetch(api || './order.json')
 if(!response.ok) throw Error()
 order = await response.json()
 if(api) $('#stage').selectedIndex = order.stage
 $('#number').textContent = document.title = 'Заявка №'+order.number
 const p = order.payer
 $('#payer').innerHTML = `<h3>${p.name}</h3>ИНН ${p.inn} · КПП ${p.kpp}<p>${p.address}<br>${p.email}</p>${p.note}`
 $('#company').onclick = $('#details').onclick = ()=>$('dialog').showModal()
 $('#stage').onchange=api ? event => change({action:'demo',stage:event.target.selectedIndex}) : reset
 $('#query').oninput=renderRows
 render()
}
start().catch(()=>{$('main').innerHTML='<p>Не удалось загрузить заявку. Проверьте соединение и <a href="./">повторите попытку</a>.</p>'})
