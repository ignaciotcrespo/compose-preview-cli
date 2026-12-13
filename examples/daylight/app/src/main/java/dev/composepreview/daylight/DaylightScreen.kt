package dev.composepreview.daylight

import android.content.res.Configuration
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.tooling.preview.Preview
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

private val Forest = Color(0xFF183F35)
private val Lime = Color(0xFFD5EF82)
private val Cream = Color(0xFFF5F4EA)

/** Static data and drawn artwork: the same screen works in the app and in Layoutlib. */
@Composable
fun DaylightScreen(dark: Boolean = isSystemInDarkTheme()) {
    val background = if (dark) Color(0xFF101F1A) else Cream
    val ink = if (dark) Cream else Forest
    val muted = if (dark) Color(0xFFAABDB1) else Color(0xFF65766B)
    val card = if (dark) Color(0xFF20362C) else Color.White

    BoxWithConstraints(Modifier.fillMaxSize().background(background)) {
        val wide = maxWidth >= 600.dp
        val padding = if (wide) 32.dp else 24.dp
        Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(padding)) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Label("D A Y L I G H T", 13, ink, FontWeight.Bold)
                    Spacer(Modifier.height(8.dp))
                    Label("A little further outside.", 13, muted)
                }
                Box(Modifier.size(42.dp).background(Lime, CircleShape), contentAlignment = Alignment.Center) {
                    Label("JD", 13, Forest, FontWeight.Bold)
                }
            }
            Spacer(Modifier.height(32.dp))
            Label("Make room\nfor the outdoors.", if (wide) 42 else 34, ink, FontWeight.Bold)
            Spacer(Modifier.height(12.dp))
            Label("Your next good day starts with a trail.", 15, muted)
            Spacer(Modifier.height(26.dp))
            if (wide) {
                Row(horizontalArrangement = Arrangement.spacedBy(24.dp)) {
                    FeaturedTrail(Modifier.weight(1.15f))
                    Column(Modifier.weight(1f)) {
                        WeeklyGoal(card, ink, muted)
                        Spacer(Modifier.height(24.dp))
                        NearbyTrails(card, ink, muted)
                    }
                }
            } else {
                FeaturedTrail(Modifier.fillMaxWidth())
                Spacer(Modifier.height(20.dp))
                WeeklyGoal(card, ink, muted)
                Spacer(Modifier.height(26.dp))
                NearbyTrails(card, ink, muted)
            }
            Spacer(Modifier.height(28.dp))
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                Label("Explore", 13, ink, FontWeight.Bold)
                Label("Saved trails", 13, muted)
                Label("Your journal", 13, muted)
            }
            Spacer(Modifier.height(12.dp))
        }
    }
}

@Composable
private fun FeaturedTrail(modifier: Modifier) {
    Column(modifier.clip(RoundedCornerShape(24.dp)).background(Forest)) {
        Landscape(Modifier.fillMaxWidth().height(128.dp))
        Column(Modifier.padding(22.dp)) {
            Label("WEEKEND PICK", 11, Lime, FontWeight.Bold)
            Spacer(Modifier.height(8.dp))
            Label("Take the scenic route.", 25, Cream, FontWeight.Bold)
            Spacer(Modifier.height(10.dp))
            Label("Pine Ridge Loop  /  5.2 km  /  Easy", 13, Color(0xFFCAD8CE))
            Spacer(Modifier.height(20.dp))
            Box(Modifier.fillMaxWidth().background(Lime, RoundedCornerShape(14.dp)).padding(15.dp), contentAlignment = Alignment.Center) {
                Label("Find your trail  →", 14, Forest, FontWeight.Bold)
            }
        }
    }
}

@Composable
private fun WeeklyGoal(card: Color, ink: Color, muted: Color) {
    Column(Modifier.fillMaxWidth().background(card, RoundedCornerShape(20.dp)).padding(20.dp)) {
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Label("A breath of fresh air", 16, ink, FontWeight.Bold)
                Spacer(Modifier.height(6.dp))
                Label("This week's outdoor goal", 12, muted)
            }
            Label("3 / 5", 22, ink, FontWeight.Bold)
        }
        Spacer(Modifier.height(16.dp))
        Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            repeat(5) { index ->
                Box(Modifier.weight(1f).height(6.dp).background(if (index < 3) Color(0xFF8CAD69) else muted.copy(alpha = 0.15f), CircleShape))
            }
        }
    }
}

@Composable
private fun NearbyTrails(card: Color, ink: Color, muted: Color) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
        Label("Close to home", 20, ink, FontWeight.Bold)
        Label("View all →", 12, muted)
    }
    Spacer(Modifier.height(14.dp))
    Row(Modifier.fillMaxWidth().background(card, RoundedCornerShape(18.dp)).padding(14.dp), verticalAlignment = Alignment.CenterVertically) {
        Landscape(Modifier.size(58.dp).clip(RoundedCornerShape(12.dp)))
        Spacer(Modifier.width(14.dp))
        Column(Modifier.weight(1f)) {
            Label("Willow Creek", 15, ink, FontWeight.Bold)
            Spacer(Modifier.height(5.dp))
            Label("2.8 km  ·  Easy  ·  12 min away", 12, muted)
        }
    }
}

@Composable
private fun Label(text: String, size: Int, color: Color, weight: FontWeight = FontWeight.Normal) {
    BasicText(text, style = TextStyle(color = color, fontSize = size.sp, lineHeight = (size * 1.2f).sp, fontWeight = weight))
}

@Composable
private fun Landscape(modifier: Modifier) {
    Canvas(modifier.background(Color(0xFFBFCFB1))) {
        val w = size.width
        val h = size.height
        drawCircle(Color(0xFFF1E7B4), h * 0.18f, Offset(w * 0.76f, h * 0.28f))
        drawPath(Path().apply {
            moveTo(0f, h * 0.8f); lineTo(w * 0.25f, h * 0.18f)
            lineTo(w * 0.51f, h * 0.8f); lineTo(w * 0.72f, h * 0.35f)
            lineTo(w, h * 0.83f); lineTo(w, h); lineTo(0f, h); close()
        }, Color(0xFF6F9279))
        drawPath(Path().apply {
            moveTo(0f, h * 0.76f)
            cubicTo(w * 0.35f, h * 0.3f, w * 0.6f, h * 1.2f, w, h * 0.6f)
            lineTo(w, h); lineTo(0f, h); close()
        }, Color(0xFF375E49))
        drawPath(Path().apply {
            moveTo(w * 0.6f, h * 1.08f)
            cubicTo(w * 0.35f, h * 0.65f, w * 0.82f, h * 0.88f, w * 0.57f, h * 0.59f)
        }, Color(0xFFD5D5A8), style = Stroke(h * 0.035f, cap = StrokeCap.Round))
    }
}

@Preview(name = "Daylight", widthDp = 412, heightDp = 915, showBackground = true)
@Composable
fun DaylightPreview() = DaylightScreen(dark = false)

@Preview(name = "Daylight at dusk", widthDp = 412, heightDp = 915, uiMode = Configuration.UI_MODE_NIGHT_YES)
@Composable
fun DaylightDarkPreview() = DaylightScreen(dark = true)

@Preview(name = "Light", widthDp = 412, heightDp = 915)
@Preview(name = "Dark", widthDp = 412, heightDp = 915, uiMode = Configuration.UI_MODE_NIGHT_YES)
@Retention(AnnotationRetention.BINARY)
@Target(AnnotationTarget.FUNCTION)
annotation class DaylightThemes

@DaylightThemes
@Composable
fun DaylightThemesPreview() = DaylightScreen()
