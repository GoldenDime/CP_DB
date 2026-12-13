@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class, androidx.compose.foundation.layout.ExperimentalLayoutApi::class)
package ru.mai.points

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.*
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.launch
import ru.mai.points.data.*
import ru.mai.points.ui.MerchArt

internal val Ink=Color(0xFF182230)
internal val Muted=Color(0xFF667085)
internal val Blue=Color(0xFF2458D3)
internal val Line=Color(0xFFE4E8EF)
internal val Paper=Color(0xFFF6F8FB)
internal val Soft=Color(0xFFEDF2FF)
internal val Green=Color(0xFF27654A)
internal val Red=Color(0xFFA12B3B)
internal val AppColors=lightColorScheme(primary=Blue,onPrimary=Color.White,background=Paper,surface=Color.White,surfaceContainer=Paper,onSurface=Ink,onBackground=Ink,onSurfaceVariant=Muted,outline=Line,secondaryContainer=Soft,onSecondaryContainer=Blue)
private enum class Screen { HOME, ATTENDANCE, STORE, ORDERS, HISTORY, ORDER, SCHEDULE, LESSON, LOOKUP, CATALOG, EDIT, AUTH }
private data class NavItem(val screen:Screen,val label:String,val icon:ImageVector)

@Composable fun PointsApp(repository:PointsRepository=remember{MockPointsRepository()}) {
    val data=repository.state
    var role by remember{mutableStateOf(ru.mai.points.data.Role.STUDENT)}
    var screen by remember{mutableStateOf(Screen.HOME)}
    var selectedOrder by remember{mutableStateOf<Int?>(null)}
    var selectedLesson by remember{mutableStateOf(1)}
    var editProduct by remember{mutableStateOf<Product?>(null)}
    var buyProduct by remember{mutableStateOf<Product?>(null)}
    var confirmation by remember{mutableStateOf<Pair<String,()->Unit>?>(null)}
    var purchaseKey by remember{mutableStateOf(0)}
    val snack=remember{SnackbarHostState()};val scope=rememberCoroutineScope()
    fun notify(result:ActionResult){scope.launch{snack.currentSnackbarData?.dismiss();snack.showSnackbar(result.message)}}
    fun switchRole(next:ru.mai.points.data.Role){role=next;screen=when(next){ru.mai.points.data.Role.STUDENT->Screen.HOME;ru.mai.points.data.Role.TEACHER->Screen.SCHEDULE;ru.mai.points.data.Role.SHOP->Screen.LOOKUP}}
    val items=when(role){
        ru.mai.points.data.Role.STUDENT->listOf(NavItem(Screen.HOME,"Главная",Icons.Outlined.Home),NavItem(Screen.ATTENDANCE,"Посещаемость",Icons.Outlined.EventAvailable),NavItem(Screen.STORE,"Магазин",Icons.Outlined.ShoppingBag),NavItem(Screen.ORDERS,"Мои заказы",Icons.Outlined.Inventory2))
        ru.mai.points.data.Role.TEACHER->listOf(NavItem(Screen.SCHEDULE,"Расписание",Icons.Outlined.CalendarMonth))
        ru.mai.points.data.Role.SHOP->listOf(NavItem(Screen.LOOKUP,"Выдача и возврат",Icons.Outlined.QrCodeScanner),NavItem(Screen.CATALOG,"Товары",Icons.Outlined.Inventory2))
    }
    fun active(item:NavItem)=item.screen==screen||when(screen){Screen.HISTORY->item.screen==Screen.HOME;Screen.ORDER->item.screen==Screen.ORDERS;Screen.LESSON->item.screen==Screen.SCHEDULE;Screen.EDIT->item.screen==Screen.CATALOG;else->false}
    MaterialTheme(colorScheme=AppColors){
        BoxWithConstraints(Modifier.fillMaxSize().background(Paper)){
            val compact=maxWidth<760.dp
            Column(Modifier.fillMaxSize()){
                Row(Modifier.fillMaxWidth().background(Soft).horizontalScroll(rememberScrollState()).padding(horizontal=if(compact)12.dp else 28.dp,vertical=6.dp),verticalAlignment=Alignment.CenterVertically,horizontalArrangement=Arrangement.spacedBy(8.dp)){
                    Text("ДЕМО",color=Blue,fontSize=11.sp,fontWeight=FontWeight.Medium)
                    ru.mai.points.data.Role.entries.forEach{r->FilterChip(selected=role==r&&screen!=Screen.AUTH,onClick={switchRole(r)},label={Text(r.label)})}
                    TextButton(onClick={screen=Screen.AUTH}){Text("Вход")}
                    TextButton(onClick={confirmation="Сбросить демонстрацию?" to {repository.reset();selectedOrder=null;switchRole(ru.mai.points.data.Role.STUDENT);notify(ActionResult(true,"Исходные данные восстановлены"))}}){Icon(Icons.Outlined.RestartAlt,null,Modifier.size(17.dp));Spacer(Modifier.width(5.dp));Text("Сбросить")}
                }
                Row(Modifier.fillMaxWidth().background(Color.White).padding(horizontal=if(compact)16.dp else 28.dp,vertical=18.dp),verticalAlignment=Alignment.CenterVertically,horizontalArrangement=Arrangement.SpaceBetween){
                    Row(verticalAlignment=Alignment.CenterVertically,horizontalArrangement=Arrangement.spacedBy(12.dp)){
                        Surface(color=Soft,shape=RoundedCornerShape(12.dp)){Text("м",Modifier.padding(horizontal=12.dp,vertical=4.dp),fontSize=26.sp,color=Blue,fontWeight=FontWeight.Medium)}
                        Column{Text("Баллы МАИ",fontSize=18.sp,fontWeight=FontWeight.Medium);if(!compact)Text("Посещай. Копи. Выбирай.",fontSize=12.sp,color=Muted)}
                    }
                    Column(horizontalAlignment=Alignment.End){Text(when(role){ru.mai.points.data.Role.STUDENT->data.students.first().name;ru.mai.points.data.Role.TEACHER->"Павел Сергеев";ru.mai.points.data.Role.SHOP->"Ирина Волкова"},fontSize=if(compact)12.sp else 14.sp);Text(if(role==ru.mai.points.data.Role.STUDENT)data.students.first().group else role.label,fontSize=11.sp,color=Muted)}
                }
                HorizontalDivider(color=Line)
                Row(Modifier.weight(1f)){
                    if(!compact&&screen!=Screen.AUTH)Column(Modifier.width(204.dp).fillMaxHeight().background(Color.White).padding(14.dp,24.dp),verticalArrangement=Arrangement.spacedBy(8.dp)){
                        items.forEach{item->Surface(onClick={screen=item.screen},color=if(active(item))Soft else Color.White,shape=RoundedCornerShape(12.dp),modifier=Modifier.fillMaxWidth().semantics{contentDescription=item.label;selected=active(item)}){Row(Modifier.padding(14.dp),verticalAlignment=Alignment.CenterVertically,horizontalArrangement=Arrangement.spacedBy(12.dp)){Icon(item.icon,null,tint=if(active(item))Blue else Muted,modifier=Modifier.size(20.dp));Text(item.label,fontSize=14.sp,color=if(active(item))Blue else Muted)}}}
                        Spacer(Modifier.weight(1f));Text("16 ноября 2026\nДемонстрационный день",color=Muted,fontSize=11.sp,modifier=Modifier.padding(14.dp))
                    }
                    Box(Modifier.weight(1f).fillMaxHeight()){
                        key(screen){Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(if(compact)16.dp else 32.dp),verticalArrangement=Arrangement.spacedBy(24.dp)){
                            when(screen){
                                Screen.HOME->Home(data,{screen=Screen.STORE},{screen=Screen.HISTORY}){selectedOrder=it;screen=Screen.ORDER}
                                Screen.HISTORY->History(data){screen=Screen.HOME}
                                Screen.ATTENDANCE->Attendance(data)
                                Screen.STORE->Store(data){buyProduct=it;purchaseKey++}
                                Screen.ORDERS->Orders(data){selectedOrder=it;screen=Screen.ORDER}
                                Screen.ORDER->OrderDetail(data,selectedOrder,{screen=Screen.ORDERS}){id->confirmation="Отменить заказ? Баллы вернутся на баланс." to {notify(repository.cancel(id))}}
                                Screen.SCHEDULE->Schedule(data){selectedLesson=it;screen=Screen.LESSON}
                                Screen.LESSON->LessonAttendance(repository,selectedLesson,{screen=Screen.SCHEDULE},::notify)
                                Screen.LOOKUP->ShopLookup(repository,::notify){id->confirmation="Принять товар обратно и вернуть баллы студенту?" to {notify(repository.returnOrder(id))}}
                                Screen.CATALOG->Catalog(data){editProduct=it;screen=Screen.EDIT}
                                Screen.EDIT->ProductEditor(editProduct,{screen=Screen.CATALOG}){product->val result=repository.saveProduct(product);notify(result);if(result.success)screen=Screen.CATALOG}
                                Screen.AUTH->Auth{name->if(name.isNotBlank())repository.renameStudent(name);switchRole(ru.mai.points.data.Role.STUDENT);notify(ActionResult(true,"Открыт демонстрационный кабинет"))}
                            }
                            Spacer(Modifier.height(12.dp))
                        }}
                        SnackbarHost(snack,Modifier.align(Alignment.BottomCenter).padding(12.dp))
                    }
                }
                if(compact&&screen!=Screen.AUTH){HorizontalDivider(color=Line);NavigationBar(containerColor=Color.White,tonalElevation=0.dp){items.forEach{item->NavigationBarItem(selected=active(item),onClick={screen=item.screen},icon={Icon(item.icon,null,Modifier.size(21.dp))},label={Text(item.label,fontSize=10.sp,maxLines=1)},colors=NavigationBarItemDefaults.colors(indicatorColor=Soft,selectedIconColor=Blue,selectedTextColor=Blue))}}}
            }
        }
        buyProduct?.let{selected->val p=data.products.find{it.id==selected.id}?:selected;val available=p.onSale&&p.stock>0&&data.balance()>=p.price
            AlertDialog(onDismissRequest={buyProduct=null},title={Text(p.name)},text={Column(verticalArrangement=Arrangement.spacedBy(16.dp)){MerchArt(p.kind,Modifier.fillMaxWidth().height(140.dp));Text(p.description,color=Muted);Text("${p.price} ${pointsWord(p.price)}",fontSize=24.sp,fontWeight=FontWeight.Medium);Text(if(available)"После покупки останется ${data.balance()-p.price} ${pointsWord(data.balance()-p.price)}" else if(p.stock==0)"Нет в наличии" else "Не хватает ${p.price-data.balance()} ${pointsWord(p.price-data.balance())}",color=Muted)}},confirmButton={Button(enabled=available,onClick={val result=repository.purchase(p.id,"demo-purchase-$purchaseKey");notify(result);if(result.success){selectedOrder=result.orderId;buyProduct=null;screen=Screen.ORDER}}){Text("Купить за ${p.price} ${pointsWord(p.price)}")}},dismissButton={TextButton(onClick={buyProduct=null}){Text("Назад")}},containerColor=Color.White)
        }
        confirmation?.let{(title,action)->AlertDialog(onDismissRequest={confirmation=null},title={Text(title)},confirmButton={Button(onClick={confirmation=null;action()}){Text("Подтвердить")}},dismissButton={TextButton(onClick={confirmation=null}){Text("Назад")}},containerColor=Color.White)}
    }
}

@Composable internal fun Heading(title:String,subtitle:String="",back:(()->Unit)?=null){Column(verticalArrangement=Arrangement.spacedBy(8.dp)){if(back!=null)TextButton(onClick=back,contentPadding=PaddingValues(0.dp)){Icon(Icons.AutoMirrored.Outlined.ArrowBack,null,Modifier.size(18.dp));Spacer(Modifier.width(8.dp));Text("Назад")};Text(title,fontSize=28.sp,fontWeight=FontWeight.Medium,lineHeight=34.sp);if(subtitle.isNotEmpty())Text(subtitle,color=Muted,fontSize=14.sp,lineHeight=21.sp)}}
@Composable internal fun Panel(modifier:Modifier=Modifier,content:@Composable ColumnScope.()->Unit){Surface(modifier.fillMaxWidth(),color=Color.White,shape=RoundedCornerShape(16.dp),border=BorderStroke(1.dp,Line)){Column(Modifier.padding(24.dp),verticalArrangement=Arrangement.spacedBy(16.dp),content=content)}}
@Composable internal fun Tag(text:String,positive:Boolean=false){Surface(color=if(positive)Soft else Paper,shape=RoundedCornerShape(8.dp)){Text(text,Modifier.padding(9.dp,5.dp),color=if(positive)Blue else Muted,fontSize=12.sp)}}
@Composable internal fun SectionTitle(title:String,action:String?=null,onClick:()->Unit={}){FlowRow(Modifier.fillMaxWidth(),horizontalArrangement=Arrangement.SpaceBetween,verticalArrangement=Arrangement.spacedBy(4.dp)){Text(title,fontSize=19.sp,fontWeight=FontWeight.Medium,modifier=Modifier.align(Alignment.CenterVertically));if(action!=null)TextButton(onClick=onClick){Text(action)}}}
@Composable
internal fun Choice(label: String, options: List<String>, value: String, onChange: (String) -> Unit) {
    var expanded by remember { mutableStateOf(false) }
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(label, fontSize = 12.sp, color = Muted)
        OutlinedButton(onClick = { expanded = !expanded }, shape = RoundedCornerShape(10.dp)) {
            Text(value)
            Spacer(Modifier.width(12.dp))
            Icon(if (expanded) Icons.Outlined.ExpandLess else Icons.Outlined.ExpandMore, null)
        }
        if (expanded) {
            Surface(shape = RoundedCornerShape(10.dp), border = BorderStroke(1.dp, Line), color = Color.White) {
                Column(Modifier.heightIn(max = 240.dp).verticalScroll(rememberScrollState()).padding(4.dp)) {
                    options.forEach { option ->
                        TextButton(onClick = { expanded = false; onChange(option) }) { Text(option) }
                    }
                }
            }
        }
    }
}

@Composable private fun Home(data:AppData,onStore:()->Unit,onHistory:()->Unit,onOrder:(Int)->Unit){
    val firstName=data.students.first().name.split(" ").getOrElse(1){"студент"}
    Heading("Хорошего дня, $firstName","Каждая посещённая пара приближает к приятному.")
    Panel{BoxWithConstraints{val wide=maxWidth>450.dp;val content:@Composable ()->Unit={Column(verticalArrangement=Arrangement.spacedBy(6.dp)){Text("Ваш баланс",color=Muted,fontSize=14.sp);Row(verticalAlignment=Alignment.Bottom,horizontalArrangement=Arrangement.spacedBy(8.dp)){Text(data.balance().toString(),fontSize=44.sp,fontWeight=FontWeight.Medium);Text(pointsWord(data.balance()),color=Muted,modifier=Modifier.padding(bottom=8.dp))};Text("Баллы за посещение занятий",fontSize=13.sp,color=Muted)}}
        if(wide)Row(Modifier.fillMaxWidth(),horizontalArrangement=Arrangement.SpaceBetween,verticalAlignment=Alignment.CenterVertically){content();Button(onClick=onStore,shape=RoundedCornerShape(12.dp),modifier=Modifier.heightIn(min=46.dp)){Text("Выбрать мерч")}}else Column(verticalArrangement=Arrangement.spacedBy(20.dp)){content();Button(onClick=onStore,shape=RoundedCornerShape(12.dp),modifier=Modifier.fillMaxWidth().heightIn(min=46.dp)){Text("Выбрать мерч")}}
    }}
    data.orders.firstOrNull{it.studentId==1&&it.status==OrderStatus.CREATED}?.let{order->Panel{SectionTitle("Можно забирать","Открыть заказ"){onOrder(order.id)};Text("${order.name} · ${order.code}",color=Muted)}}
    SectionTitle("Последние операции","Вся история",onHistory);Panel{MovementRows(data.movements.filter{it.studentId==1}.take(3))}
}
@Composable private fun MovementRows(list:List<Movement>){if(list.isEmpty())Text("Операций за этот период нет",color=Muted);list.forEachIndexed{index,m->Row(Modifier.fillMaxWidth(),horizontalArrangement=Arrangement.spacedBy(16.dp),verticalAlignment=Alignment.CenterVertically){Column(Modifier.weight(1f),verticalArrangement=Arrangement.spacedBy(5.dp)){Text(m.title,fontSize=14.sp);Text(m.date,fontSize=12.sp,color=Muted);m.cancelled?.let{Text(it,fontSize=12.sp,color=Muted)}};Text((if(m.value>0)"+" else "")+m.value,color=if(m.cancelled!=null)Muted else if(m.value>0)Green else Ink,fontSize=16.sp,textDecoration=if(m.cancelled!=null)TextDecoration.LineThrough else TextDecoration.None)};if(index<list.lastIndex)HorizontalDivider(color=Line)}}
@Composable private fun History(data:AppData,back:()->Unit){
    var kind by remember{mutableStateOf("Все")};var period by remember{mutableStateOf("Семестр")};var limit by remember{mutableStateOf(50)}
    val list=data.movements.filter{it.studentId==1&&(period!="Сегодня"||it.date.startsWith("16 ноября"))&&(kind=="Все"||(kind=="Покупки"&&it.type==MovementType.PURCHASE)||(kind=="Посещения"&&it.type!=MovementType.PURCHASE))}
    Heading("История баллов","Откуда пришли баллы и на что потрачены.",back);FlowRow(horizontalArrangement=Arrangement.spacedBy(8.dp)){listOf("Все","Посещения","Покупки").forEach{FilterChip(selected=kind==it,onClick={kind=it;limit=50},label={Text(it)})}};Choice("Период",listOf("Семестр","Сегодня"),period){period=it;limit=50};Panel{MovementRows(list.take(limit));if(list.size>limit)TextButton(onClick={limit+=50}){Text("Показать ещё")}}
}
@Composable private fun Attendance(data:AppData){
    var period by remember{mutableStateOf("Текущий семестр")};var limit by remember{mutableStateOf(20)}
    val lessons=data.lessons.filter{data.present(it.id,1)!=null&&(period!="Сегодня"||it.relativeDay==0)}.sortedByDescending{it.relativeDay};val attended=lessons.count{data.present(it.id,1)==true}
    Heading("Посещаемость","Отметки, которые сохранили преподаватели.");Choice("Период",listOf("Текущий семестр","Сегодня"),period){period=it;limit=20}
    Panel{SectionTitle("Посещено $attended из ${lessons.size}");Text(if(lessons.isEmpty())"За этот период отметок ещё нет" else "${attended*100/lessons.size}% посещаемости",color=Muted)}
    if(lessons.isNotEmpty())Panel{lessons.take(limit).forEachIndexed{index,l->Row(Modifier.fillMaxWidth(),verticalAlignment=Alignment.CenterVertically,horizontalArrangement=Arrangement.spacedBy(12.dp)){Column(Modifier.weight(1f),verticalArrangement=Arrangement.spacedBy(5.dp)){Text(l.title,fontSize=14.sp);Text("${l.date} · ${l.slot}-я пара · ${l.kind}",color=Muted,fontSize=12.sp);Text(if(data.present(l.id,1)==true)"Присутствовала" else "Пропуск",fontSize=12.sp,color=Muted)};Text(if(data.present(l.id,1)==true)"+1" else "0",color=if(data.present(l.id,1)==true)Green else Muted)};if(index<minOf(limit,lessons.size)-1)HorizontalDivider(color=Line)};if(lessons.size>limit)TextButton(onClick={limit+=20}){Text("Показать ещё")}}
}
@Composable private fun Store(data:AppData,onSelect:(Product)->Unit){
    Heading("Немного МАИ с собой","Мерч за ваши посещения. На балансе ${data.balance()} ${pointsWord(data.balance())}.")
    BoxWithConstraints{val columns=if(maxWidth>=820.dp)3 else if(maxWidth>=500.dp)2 else 1
        Column(verticalArrangement=Arrangement.spacedBy(18.dp)){data.products.filter{it.onSale}.chunked(columns).forEach{row->Row(horizontalArrangement=Arrangement.spacedBy(18.dp)){row.forEach{p->Surface(Modifier.weight(1f),shape=RoundedCornerShape(16.dp),color=Color.White,border=BorderStroke(1.dp,Line)){Column{MerchArt(p.kind,Modifier.fillMaxWidth().height(170.dp));Column(Modifier.padding(20.dp),verticalArrangement=Arrangement.spacedBy(10.dp)){Text(p.name,fontSize=19.sp,fontWeight=FontWeight.Medium);Text("${p.price} ${pointsWord(p.price)}",fontSize=20.sp,fontWeight=FontWeight.Medium);Text(if(p.stock==0)"Нет в наличии" else "В наличии: ${p.stock}",color=Muted,fontSize=12.sp);if(data.balance()<p.price&&p.stock>0)Text("Не хватает ${p.price-data.balance()} ${pointsWord(p.price-data.balance())}",color=Muted,fontSize=12.sp);OutlinedButton(onClick={onSelect(p)},modifier=Modifier.fillMaxWidth(),shape=RoundedCornerShape(10.dp)){Text("Подробнее")}}}}};repeat(columns-row.size){Spacer(Modifier.weight(1f))}}}}
    }
}
@Composable private fun Orders(data:AppData,onOrder:(Int)->Unit){Heading("Мои заказы","Код понадобится при получении в магазине.");val orders=data.orders.filter{it.studentId==1}.sortedBy{if(it.status==OrderStatus.CREATED)0 else 1};if(orders.isEmpty())Panel{Text("Здесь будут ваши покупки",fontSize=20.sp);Text("Выберите что-нибудь приятное в магазине.",color=Muted)};orders.forEach{o->Panel{FlowRow(Modifier.fillMaxWidth(),horizontalArrangement=Arrangement.SpaceBetween){Column(verticalArrangement=Arrangement.spacedBy(8.dp)){Text(o.name,fontSize=18.sp,fontWeight=FontWeight.Medium);Text("${o.price} ${pointsWord(o.price)}",color=Muted,fontSize=14.sp);Tag(o.status.label,o.status==OrderStatus.CREATED)};TextButton(onClick={onOrder(o.id)}){Text("Открыть заказ")}}}}}
@Composable private fun OrderDetail(data:AppData,id:Int?,back:()->Unit,onCancel:(Int)->Unit){val order=data.orders.find{it.id==id&&it.studentId==1};Heading("Ваш заказ",order?.status?.label?:"Заказ не найден",back);if(order==null)return
    Panel{SectionTitle(order.name);Tag(order.status.label,order.status==OrderStatus.CREATED);Text(order.code,fontSize=36.sp,letterSpacing=5.sp,fontWeight=FontWeight.Medium,modifier=Modifier.semantics{contentDescription="Код выдачи ${order.code}"});Text(when(order.status){OrderStatus.CREATED->"Покажите код сотруднику магазина.";OrderStatus.ISSUED->"Заказ получен. Возврат через сотрудника магазина в течение 14 дней после выдачи.";OrderStatus.CANCELLED->"Заказ отменён. Баллы возвращены.";OrderStatus.RETURNED->"Возврат принят. Баллы возвращены."},color=Muted);HorizontalDivider(color=Line);Text("Получатель: ${data.students.first().name}",fontSize=14.sp);Text("${data.students.first().group} · ${order.price} ${pointsWord(order.price)}",fontSize=14.sp,color=Muted);if(order.status==OrderStatus.CREATED)TextButton(onClick={onCancel(order.id)}){Text("Отменить заказ",color=Red)}}
}
@Composable private fun Schedule(data:AppData,onLesson:(Int)->Unit){
    var date by remember{mutableStateOf("Сегодня, 16 ноября")};Heading("Ваши занятия","Расписание и отметки посещаемости.");Choice("Дата",listOf("Сегодня, 16 ноября","Завтра, 17 ноября","13 ноября"),date){date=it}
    val lessons=data.lessons.filter{when(date){"Сегодня, 16 ноября"->it.relativeDay==0;"Завтра, 17 ноября"->it.relativeDay==1;else->it.id in 10..13}}
    lessons.forEach{lesson->Surface(onClick={onLesson(lesson.id)},color=Color.White,shape=RoundedCornerShape(16.dp),border=BorderStroke(1.dp,Line),modifier=Modifier.fillMaxWidth()){Column(Modifier.padding(24.dp),verticalArrangement=Arrangement.spacedBy(12.dp)){FlowRow(Modifier.fillMaxWidth(),horizontalArrangement=Arrangement.SpaceBetween){Text("${lesson.slot}-я пара · ${lesson.time}",fontSize=14.sp,color=Muted);Tag(if(lesson.relativeDay<0)"Зафиксировано" else if(data.attendances.keys.any{it.startsWith("${lesson.id}:")})"Отмечено" else "Не отмечено")};Text(lesson.title,fontSize=21.sp,fontWeight=FontWeight.Medium);Text("${lesson.kind} · аудитория ${lesson.room}",color=Muted,fontSize=14.sp);Text("М8О-201БВ-25",color=Muted,fontSize=14.sp)}}}
}
@Composable private fun LessonAttendance(repository:PointsRepository,id:Int,back:()->Unit,notify:(ActionResult)->Unit){
    val data=repository.state;val lesson=data.lessons.first{it.id==id};val initial=remember(id,data.attendances){data.students.associate{it.id to(data.present(id,it.id)?:true)}}
    var values by remember(id,initial){mutableStateOf(initial)};var query by remember(id){mutableStateOf("")};var discard by remember{mutableStateOf(false)};val dirty=values!=initial;val editable=lesson.relativeDay==data.day&&data.hour>=lesson.startHour
    Heading(lesson.title,"${lesson.date} · ${lesson.time} · аудитория ${lesson.room}"){if(dirty)discard=true else back()}
    if(!editable)Panel{Text(if(lesson.relativeDay<data.day)"Отметка зафиксирована. Исправить может администратор." else "Пара ещё не началась. Отметка откроется в ${lesson.time.substringBefore('–')}.",color=Muted)}
    Panel{SectionTitle("М8О-201БВ-25");Text("Присутствуют ${values.values.count{it}} из ${values.size}",color=Muted,fontSize=14.sp)
        OutlinedTextField(query,{query=it},label={Text("Найти студента")},singleLine=true,leadingIcon={Icon(Icons.Outlined.Search,null)},modifier=Modifier.fillMaxWidth(),shape=RoundedCornerShape(12.dp))
        if(editable)FlowRow(horizontalArrangement=Arrangement.spacedBy(12.dp)){TextButton(onClick={values=values.mapValues{true}}){Text("Отметить всех")};TextButton(onClick={values=values.mapValues{false}}){Text("Снять со всех")};Button(onClick={notify(repository.saveAttendance(id,values))},shape=RoundedCornerShape(12.dp)){Text("Сохранить отметки")}}
        data.students.filter{it.name.contains(query,ignoreCase=true)}.forEach{student->Row(Modifier.fillMaxWidth().heightIn(min=48.dp).toggleable(value=values[student.id]==true,enabled=editable,role=androidx.compose.ui.semantics.Role.Checkbox,onValueChange={value->values=values+(student.id to value)}),verticalAlignment=Alignment.CenterVertically,horizontalArrangement=Arrangement.spacedBy(12.dp)){Checkbox(checked=values[student.id]==true,onCheckedChange=null,enabled=editable);Text(student.name,fontSize=14.sp,modifier=Modifier.weight(1f))};HorizontalDivider(color=Line)}
        if(editable){Text(if(dirty)"Есть несохранённые изменения" else if(data.attendances.keys.any{it.startsWith("$id:")})"Отметки сохранены" else "Снимите отметки у отсутствующих",color=Muted,fontSize=12.sp);Button(onClick={notify(repository.saveAttendance(id,values))},shape=RoundedCornerShape(12.dp),modifier=Modifier.heightIn(min=46.dp)){Text("Сохранить отметки")}}
    };Text("Изменения доступны до полуночи дня занятия.",fontSize=12.sp,color=Muted)
    if(discard)AlertDialog(onDismissRequest={discard=false},title={Text("Выйти без сохранения?")},text={Text("Изменения отметок будут потеряны.")},confirmButton={TextButton(onClick={discard=false;back()}){Text("Выйти")}},dismissButton={TextButton(onClick={discard=false}){Text("Остаться")}})
}
@Composable private fun ShopLookup(repository:PointsRepository,notify:(ActionResult)->Unit,onReturn:(Int)->Unit){
    val data=repository.state;var code by remember{mutableStateOf("")};var found by remember{mutableStateOf<Int?>(null)};var searched by remember{mutableStateOf(false)}
    fun search(){found=data.orders.firstOrNull{it.code.equals(code.trim(),true)}?.id;searched=true}
    Heading("Выдача и возврат","Найдите заказ по коду студента.")
    OutlinedTextField(code,{code=it.take(6);searched=false;found=null},label={Text("Код заказа")},placeholder={Text("MA7K2B")},singleLine=true,modifier=Modifier.fillMaxWidth(),shape=RoundedCornerShape(12.dp),keyboardOptions=KeyboardOptions(capitalization=KeyboardCapitalization.Characters,imeAction=ImeAction.Search),keyboardActions=androidx.compose.foundation.text.KeyboardActions(onSearch={search()}))
    Button(onClick={search()},enabled=code.trim().length==6,shape=RoundedCornerShape(12.dp)){Text("Найти заказ")};Text("Для демонстрации: MA7K2B — готов к выдаче, CT8P3D — срок возврата истёк. Можно использовать код покупки из кабинета студента.",color=Muted,fontSize=12.sp)
    val order=data.orders.find{it.id==found};if(searched&&order==null)Text("Заказ не найден. Проверьте код.",color=Red)
    if(order!=null)Panel{SectionTitle(order.name);Tag(order.status.label,true);val student=data.students.first{it.id==order.studentId};Text("Получатель",color=Muted,fontSize=12.sp);Text(student.name,fontSize=18.sp);Text(student.group,color=Muted,fontSize=14.sp);HorizontalDivider(color=Line);Text("Стоимость: ${order.price} ${pointsWord(order.price)}",fontSize=14.sp);Text("Код: ${order.code}",color=Muted,fontSize=14.sp)
        when(order.status){OrderStatus.CREATED->{Text("Сверьте ФИО с получателем перед выдачей.",color=Muted,fontSize=14.sp);Button(onClick={notify(repository.issue(order.id))},shape=RoundedCornerShape(12.dp)){Text("Выдать заказ")}}
            OrderStatus.ISSUED->{val days=14-(data.day-(order.issuedDay?:0));if(days>=0){Text("Возврат доступен ещё $days дн.",color=Muted,fontSize=14.sp);OutlinedButton(onClick={onReturn(order.id)}){Text("Принять возврат")}}else Text("Срок возврата истёк. Принять товар через систему нельзя.",color=Muted)}
            OrderStatus.CANCELLED->Text("Заказ отменён. Повторная выдача недоступна.",color=Muted)
            OrderStatus.RETURNED->Text("Возврат принят. Баллы возвращены студенту.",color=Muted)}
    }
}
@Composable private fun Catalog(data:AppData,onEdit:(Product?)->Unit){var showActive by remember{mutableStateOf(true)};Heading("Товары","Цены, остатки и доступность в магазине.");Button(onClick={onEdit(null)},shape=RoundedCornerShape(12.dp)){Icon(Icons.Outlined.Add,null,Modifier.size(18.dp));Spacer(Modifier.width(6.dp));Text("Добавить товар")};FlowRow(horizontalArrangement=Arrangement.spacedBy(8.dp)){FilterChip(showActive,{showActive=true},label={Text("На продаже")});FilterChip(!showActive,{showActive=false},label={Text("Снятые с продажи")})};Panel{val list=data.products.filter{it.onSale==showActive};if(list.isEmpty())Text("В этом разделе пока нет товаров",color=Muted);list.forEachIndexed{index,p->FlowRow(Modifier.fillMaxWidth(),horizontalArrangement=Arrangement.SpaceBetween){Column(verticalArrangement=Arrangement.spacedBy(5.dp)){Text(p.name,fontSize=16.sp);Text("${p.price} ${pointsWord(p.price)} · остаток ${p.stock}",color=Muted,fontSize=12.sp)};TextButton(onClick={onEdit(p)}){Text("Изменить")}};if(index<list.lastIndex)HorizontalDivider(color=Line)}}}
@Composable private fun ProductEditor(product:Product?,back:()->Unit,onSave:(Product)->Unit){
    var name by remember(product){mutableStateOf(product?.name?:"")};var description by remember(product){mutableStateOf(product?.description?:"")};var price by remember(product){mutableStateOf(product?.price?.toString()?:"")};var stock by remember(product){mutableStateOf(product?.stock?.toString()?:"0")};var onSale by remember(product){mutableStateOf(product?.onSale?:true)};var kind by remember(product){mutableStateOf(product?.kind?:"notebook")};var error by remember{mutableStateOf("")}
    Heading(if(product==null)"Новый товар" else "Изменить товар","Оформленные заказы сохраняют прежнюю цену.",back)
    Panel{OutlinedTextField(name,{name=it.take(100)},label={Text("Название")},modifier=Modifier.fillMaxWidth(),singleLine=true,shape=RoundedCornerShape(12.dp));OutlinedTextField(description,{description=it.take(2000)},label={Text("Описание")},modifier=Modifier.fillMaxWidth(),minLines=3,shape=RoundedCornerShape(12.dp));OutlinedTextField(price,{price=it.filter(Char::isDigit).take(7)},label={Text("Цена в баллах")},singleLine=true,keyboardOptions=KeyboardOptions(keyboardType=KeyboardType.Number),modifier=Modifier.fillMaxWidth(),shape=RoundedCornerShape(12.dp));OutlinedTextField(stock,{stock=it.filter(Char::isDigit).take(6)},label={Text("Остаток")},singleLine=true,keyboardOptions=KeyboardOptions(keyboardType=KeyboardType.Number),modifier=Modifier.fillMaxWidth(),shape=RoundedCornerShape(12.dp))
        Choice("Иллюстрация в демонстрации",listOf("Блокнот","Кружка","Шопер","Худи"),when(kind){"mug"->"Кружка";"bag"->"Шопер";"hoodie"->"Худи";else->"Блокнот"}){kind=when(it){"Кружка"->"mug";"Шопер"->"bag";"Худи"->"hoodie";else->"notebook"}}
        Text("В демонстрации используются встроенные иллюстрации. Загрузка фотографий подключается вместе с API.",fontSize=12.sp,color=Muted);Row(verticalAlignment=Alignment.CenterVertically,horizontalArrangement=Arrangement.spacedBy(12.dp)){Switch(onSale,{onSale=it});Text("На продаже")};if(error.isNotEmpty())Text(error,color=Red,fontSize=14.sp)
        Button(onClick={val p=price.toIntOrNull();val s=stock.toIntOrNull();if(name.isBlank()||p==null||p<=0||s==null)error="Введите название, положительную цену и остаток" else onSave(Product(product?.id?:0,name.trim(),description,p,s,onSale,kind))},shape=RoundedCornerShape(12.dp)){Text("Сохранить товар")}
    }
}
@Composable private fun Auth(onEnter:(String)->Unit){
    var stage by remember{mutableStateOf("login")};var email by remember{mutableStateOf("")};var password by remember{mutableStateOf("")};var visible by remember{mutableStateOf(false)};var name by remember{mutableStateOf("")};var code by remember{mutableStateOf("")};var consent by remember{mutableStateOf(false)};var error by remember{mutableStateOf("")};var faculty by remember{mutableStateOf(false)};var course by remember{mutableStateOf(false)};var group by remember{mutableStateOf(false)}
    Column(Modifier.widthIn(max=460.dp).fillMaxWidth(),verticalArrangement=Arrangement.spacedBy(20.dp)){
        Heading(when(stage){"login"->"Рады вас видеть";"register"->"Добро пожаловать";"code"->"Почти готово";else->"Ваша учебная группа"},"Демонстрация: используйте вымышленные данные.")
        if(stage=="group"){Choice("Факультет",listOf("Институт № 8"),if(faculty)"Институт № 8" else "Выберите факультет"){faculty=true};if(faculty)Choice("Курс",listOf("2 курс"),if(course)"2 курс" else "Выберите курс"){course=true};if(course)Choice("Группа",listOf("М8О-201БВ-25"),if(group)"М8О-201БВ-25" else "Выберите группу"){group=true};Text("Позже изменить группу сможет администратор.",color=Muted,fontSize=14.sp);Button(enabled=group,onClick={onEnter(name.trim())}){Text("Подтвердить группу")}}
        else{
            if(stage!="code")OutlinedTextField(email,{email=it},label={Text("Почта МАИ")},placeholder={Text("demo@mai.education")},singleLine=true,keyboardOptions=KeyboardOptions(keyboardType=KeyboardType.Email),modifier=Modifier.fillMaxWidth(),shape=RoundedCornerShape(12.dp))
            if(stage=="code"){Text("Письма не отправляются. Демо-код: 123456.",color=Muted,fontSize=14.sp);OutlinedTextField(code,{code=it.filter(Char::isDigit).take(6)},label={Text("Код из письма")},keyboardOptions=KeyboardOptions(keyboardType=KeyboardType.Number),modifier=Modifier.fillMaxWidth());OutlinedTextField(name,{name=it.take(150)},label={Text("ФИО")},modifier=Modifier.fillMaxWidth())}
            if(stage!="register")OutlinedTextField(password,{password=it},label={Text("Пароль")},supportingText={Text("Не менее 8 символов")},singleLine=true,visualTransformation=if(visible)VisualTransformation.None else PasswordVisualTransformation(),trailingIcon={IconButton(onClick={visible=!visible}){Icon(if(visible)Icons.Outlined.VisibilityOff else Icons.Outlined.Visibility,if(visible)"Скрыть пароль" else "Показать пароль")}},modifier=Modifier.fillMaxWidth(),shape=RoundedCornerShape(12.dp))
            if(stage=="code")Row(verticalAlignment=Alignment.CenterVertically){Checkbox(consent,{consent=it});Text("Согласен на обработку данных. В демонстрации они не отправляются на сервер.",fontSize=12.sp,color=Muted)}
            if(error.isNotEmpty())Text(error,color=Red,fontSize=14.sp,modifier=Modifier.semantics{liveRegion=LiveRegionMode.Polite})
            Button(onClick={error="";val validEmail=email.matches(Regex("[^@\\s]+@(mai\\.education|mai\\.ru)",RegexOption.IGNORE_CASE));when{stage!="code"&&!validEmail->error="Введите почту МАИ";stage=="register"->stage="code";password.length<8->error="Пароль должен содержать минимум 8 символов";stage=="login"->onEnter("");code!="123456"->error="Введите демонстрационный код 123456";name.trim().length<2->error="Введите ФИО";!consent->error="Подтвердите согласие";else->stage="group"}},modifier=Modifier.fillMaxWidth(),shape=RoundedCornerShape(12.dp)){Text(when(stage){"login"->"Войти";"register"->"Получить код";else->"Создать аккаунт"})}
            TextButton(onClick={stage=if(stage=="login")"register" else "login";error=""}){Text(if(stage=="login")"Создать аккаунт" else "Уже есть аккаунт — войти")}
        }
    }
}
