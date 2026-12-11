package fake

// Text pools for generated messages.
var englishTexts = []string{
	"hey, are you free later?",
	"Just got home, what a day",
	"Can you send me the address?",
	"lol that's hilarious \U0001F602",
	"On my way, 10 minutes",
	"Did you see the match last night?",
	"Thanks a lot!",
	"Sure, works for me",
	"Let me check and get back to you",
	"ok",
	"Happy to help. Anything else you need?",
	"I'll call you in a bit",
	"Haha no way \U0001F605",
	"Can we move it to 6 instead?",
	"Good morning! ☀️",
	"Don't forget to bring the charger \U0001F50C",
	"Reached the station. Where are you standing?",
	"Remember: the meeting is at *11 sharp*",
	"I think we should book the tickets _today_. Prices go up tomorrow.",
	"Dinner tonight?\nI was thinking that new ramen place near the metro.",
	"Shopping list:\n- milk\n- eggs\n- bread\n- coffee beans",
	"Here's the plan:\n1. Pick up the cake at 5\n2. Decorations at 6\n3. Surprise at 7!",
	"Photos from the trip are finally uploaded, check the shared album when you get a chance",
	"Wow, congratulations!! \U0001F389\U0001F389",
	"sorry, was in a meeting. what did I miss?",
	"Are we still on for Saturday?",
	"That sounds great, count me in \U0001F44D",
	"Be right back",
	"Can you review my PR when you have a minute? https://github.com/example/app/pull/482",
	"Night! Talk tomorrow \U0001F319",
}

var langTexts = map[string][]string{
	"tr": {
		"Bugün akşam buluşalım mı?",
		"Tamam, geliyorum \U0001F44D",
		"Çok teşekkürler, ellerine sağlık!",
		"Toplantı saat kaçta?",
		"Günaydın! Nasılsın?",
	},
	"hi": {
		"क्या हाल है?",
		"ठीक है, कल मिलते हैं",
		"बहुत बहुत धन्यवाद! \U0001F64F",
		"खाना खा लिया?",
	},
	"ar": {
		"مرحباً، كيف حالك؟",
		"شكراً لك",
		"سأكون هناك قريباً",
	},
	"ru": {
		"Привет! Как дела?",
		"Давай встретимся завтра",
		"Хорошо, буду в семь",
	},
	"ja": {
		"お疲れ様です！",
		"今日の夕食どうする？",
		"了解です！",
	},
	"zh": {
		"晚上一起吃饭吗？",
		"我马上到",
		"谢谢，辛苦了！",
	},
	"es": {
		"¿Quedamos mañana?",
		"Vale, perfecto",
		"Gracias por todo \U0001F64C",
	},
}

func poolFor(lang string) []string {
	if p, ok := langTexts[lang]; ok {
		return append(append([]string(nil), p...), englishTexts[:6]...)
	}
	return englishTexts
}
