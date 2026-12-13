package ru.mai.points.ui
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.sp

/** Offline product illustrations drawn by the Kotlin client. */
@Composable fun MerchArt(kind:String,modifier:Modifier=Modifier){
    val blue=Color(0xFF325CB3);val pale=Color(0xFFD9E4FA)
    Box(modifier.background(if(kind=="bag")Color(0xFFF2EEE7) else Color(0xFFEDF2FC)),contentAlignment=Alignment.Center){
        Canvas(Modifier.fillMaxSize()){
            val cx=size.width/2;val cy=size.height/2
            drawOval(Color(0x140C1C40),Offset(cx-62,cy+45),Size(124f,15f))
            when(kind){
                "mug"->{drawRoundRect(blue,Offset(cx+29,cy-30),Size(38f,58f),CornerRadius(18f),style=Stroke(10f));drawRoundRect(Color.White,Offset(cx-49,cy-48),Size(93f,99f),CornerRadius(14f));drawOval(pale,Offset(cx-46,cy-53),Size(87f,16f))}
                "bag"->{drawRoundRect(Color(0xFFEEE3CA),Offset(cx-57,cy-24),Size(114f,83f),CornerRadius(5f));drawRoundRect(Color(0xFFBBA98C),Offset(cx-26,cy-60),Size(52f,61f),CornerRadius(25f),style=Stroke(8f))}
                "hoodie"->{val p=Path().apply{moveTo(cx-29,cy-35);lineTo(cx-57,cy-19);lineTo(cx-78,cy+25);lineTo(cx-55,cy+37);lineTo(cx-40,cy+9);lineTo(cx-40,cy+58);lineTo(cx+40,cy+58);lineTo(cx+40,cy+9);lineTo(cx+55,cy+37);lineTo(cx+78,cy+25);lineTo(cx+57,cy-19);lineTo(cx+29,cy-35);close()};drawPath(p,blue);drawOval(blue,Offset(cx-31,cy-62),Size(62f,50f));drawOval(Color(0xFF213E79),Offset(cx-21,cy-53),Size(42f,34f))}
                else->{drawRoundRect(blue,Offset(cx-45,cy-58),Size(90f,118f),CornerRadius(6f));drawLine(Color(0xFF9CB5E6),Offset(cx-34,cy-53),Offset(cx-34,cy+54),3f);drawLine(Color(0xFFA7BEEA),Offset(cx+28,cy-56),Offset(cx+28,cy+57),4f)}
            }
        }
        Text("МАИ",fontSize=if(kind=="hoodie")16.sp else 19.sp,fontWeight=FontWeight.Medium,color=if(kind=="notebook"||kind=="hoodie")Color.White else blue)
    }
}
