package i18n

// Chrome of the converted page: the navigation bar and the reader controls injected into every
// generated HTML file. Short strings by design - this is the frame around a book, not an app.
//
// These words appear inside a page whose <html lang> is the *document's* language, so they also
// carry their own lang attribute; see internal/htmlgen.
//
// Order of the translations is always Codes[1:]: ru uk de it es fr pt ar hi bn ur zh.
func init() {
	Add("Search", "Поиск", "Пошук", "Suche", "Cerca", "Buscar", "Rechercher", "Pesquisar", "بحث", "खोजें", "অনুসন্ধান", "تلاش", "搜索")
	Add("Search text", "Искать текст", "Шукати текст", "Text suchen", "Cerca testo", "Buscar texto", "Rechercher du texte", "Pesquisar texto", "البحث في النص", "पाठ खोजें", "পাঠ খুঁজুন", "متن تلاش کریں", "搜索文字")
	Add("Scope", "Область", "Область", "Bereich", "Ambito", "Ámbito", "Portée", "Âmbito", "النطاق", "दायरा", "পরিসর", "دائرہ", "范围")
	Add("This page", "Эта страница", "Ця сторінка", "Diese Seite", "Questa pagina", "Esta página", "Cette page", "Esta página", "هذه الصفحة", "यह पृष्ठ", "এই পৃষ্ঠা", "یہ صفحہ", "本页")
	Add("Whole book", "Вся книга", "Уся книга", "Ganzes Buch", "Libro intero", "Libro completo", "Livre entier", "Livro inteiro", "الكتاب كله", "पूरी किताब", "সম্পূর্ণ বই", "پوری کتاب", "整本书")
	Add("Close", "Закрыть", "Закрити", "Schließen", "Chiudi", "Cerrar", "Fermer", "Fechar", "إغلاق", "बंद करें", "বন্ধ করুন", "بند کریں", "关闭")
	Add("Matches: {1} - {2}", "Найдено: {1} - {2}", "Знайдено: {1} - {2}", "Gefunden: {1} - {2}", "Trovati: {1} - {2}",
		"Encontrados: {1} - {2}", "Trouvés : {1} - {2}", "Encontrados: {1} - {2}", "النتائج: {1} - {2}",
		"परिणाम: {1} - {2}", "ফলাফল: {1} - {2}", "نتائج: {1} - {2}", "匹配：{1} - {2}")
	Add("OCR text plates", "Текстовые блоки OCR", "Текстові блоки OCR", "OCR-Textfelder", "Testo OCR", "Texto OCR", "Texte OCR", "Texto OCR", "نص التعرف الضوئي", "OCR पाठ", "OCR পাঠ", "OCR متن", "OCR 文字")
	Add("No matches found - {1}",
		"Совпадений не найдено - {1}", "Збігів не знайдено - {1}", "Keine Treffer gefunden - {1}",
		"Nessun risultato trovato - {1}", "No se encontraron coincidencias - {1}", "Aucun résultat trouvé - {1}",
		"Nenhuma correspondência encontrada - {1}", "لم يتم العثور على نتائج - {1}", "कोई परिणाम नहीं मिला - {1}",
		"কোনো ফলাফল পাওয়া যায়নি - {1}", "کوئی نتیجہ نہیں ملا - {1}", "未找到匹配项 - {1}")
	Add("This page is an image without recognized text. Convert again with image text recognition enabled.",
		"Эта страница является изображением без распознанного текста. Повторите конвертацию с распознаванием текста на изображениях.",
		"Ця сторінка є зображенням без розпізнаного тексту. Повторіть конвертацію з розпізнаванням тексту на зображеннях.",
		"Diese Seite ist ein Bild ohne erkannten Text. Konvertieren Sie erneut mit aktivierter Texterkennung für Bilder.",
		"Questa pagina è un'immagine senza testo riconosciuto. Converti di nuovo con il riconoscimento del testo nelle immagini attivo.",
		"Esta página es una imagen sin texto reconocido. Convierte de nuevo con el reconocimiento de texto en imágenes activado.",
		"Cette page est une image sans texte reconnu. Convertissez à nouveau avec la reconnaissance de texte dans les images activée.",
		"Esta página é uma imagem sem texto reconhecido. Converta novamente com o reconhecimento de texto em imagens ativado.",
		"هذه الصفحة صورة بلا نص متعرف عليه. أعد التحويل مع تفعيل التعرف على النص في الصور.",
		"यह पृष्ठ बिना पहचाने गए पाठ वाली एक छवि है। छवियों में पाठ पहचान चालू करके फिर से रूपांतरित करें।",
		"এই পৃষ্ঠাটি শনাক্ত করা পাঠ ছাড়া একটি ছবি। ছবিতে পাঠ শনাক্তকরণ চালু করে আবার রূপান্তর করুন।",
		"یہ صفحہ بغیر شناخت شدہ متن کی تصویر ہے۔ تصاویر میں متن کی شناخت فعال کر کے دوبارہ تبدیل کریں۔",
		"此页是没有识别文字的图片。请启用图片文字识别后重新转换。")
	Add("No searchable text - pages are images without recognized text. Convert again with image text recognition enabled.",
		"Нет текста для поиска - страницы являются изображениями без распознанного текста. Повторите конвертацию с распознаванием текста на изображениях.",
		"Немає тексту для пошуку - сторінки є зображеннями без розпізнаного тексту. Повторіть конвертацію з розпізнаванням тексту на зображеннях.",
		"Kein durchsuchbarer Text - die Seiten sind Bilder ohne erkannten Text. Konvertieren Sie erneut mit aktivierter Texterkennung für Bilder.",
		"Nessun testo ricercabile - le pagine sono immagini senza testo riconosciuto. Converti di nuovo con il riconoscimento del testo nelle immagini attivo.",
		"No hay texto buscable - las páginas son imágenes sin texto reconocido. Convierte de nuevo con el reconocimiento de texto en imágenes activado.",
		"Aucun texte recherchable - les pages sont des images sans texte reconnu. Convertissez à nouveau avec la reconnaissance de texte dans les images activée.",
		"Sem texto pesquisável - as páginas são imagens sem texto reconhecido. Converta novamente com o reconhecimento de texto em imagens ativado.",
		"لا يوجد نص قابل للبحث - الصفحات صور بلا نص متعرف عليه. أعد التحويل مع تفعيل التعرف على النص في الصور.",
		"खोजने योग्य पाठ नहीं है - पृष्ठ बिना पहचाने गए पाठ वाली छवियाँ हैं। छवियों में पाठ पहचान चालू करके फिर से रूपांतरित करें।",
		"খোঁজার মতো কোনো পাঠ নেই - পৃষ্ঠাগুলো শনাক্ত করা পাঠ ছাড়া ছবি। ছবিতে পাঠ শনাক্তকরণ চালু করে আবার রূপান্তর করুন।",
		"تلاش کے قابل متن موجود نہیں - صفحات بغیر شناخت شدہ متن کی تصاویر ہیں۔ تصاویر میں متن کی شناخت فعال کر کے دوبارہ تبدیل کریں۔",
		"没有可搜索的文字 - 页面是没有识别文字的图片。请启用图片文字识别后重新转换。")
	Add("Unsearchable image pages: {1}",
		"Страниц-изображений без текста: {1}", "Сторінок-зображень без тексту: {1}", "Nicht durchsuchbare Bildseiten: {1}",
		"Pagine immagine non ricercabili: {1}", "Páginas de imagen no buscables: {1}", "Pages image non recherchables : {1}",
		"Páginas de imagem não pesquisáveis: {1}", "صفحات صور غير قابلة للبحث: {1}", "न खोजे जा सकने वाले छवि पृष्ठ: {1}",
		"খোঁজা যায় না এমন ছবির পৃষ্ঠা: {1}", "ناقابلِ تلاش تصویری صفحات: {1}", "不可搜索的图片页数：{1}")
	Add("No matches in searchable text ({1} - unsearchable image pages: {2}). Convert again with image text recognition enabled.",
		"В доступном тексте совпадений нет ({1} - страниц-изображений без текста: {2}). Повторите конвертацию с распознаванием текста на изображениях.",
		"У доступному тексті збігів немає ({1} - сторінок-зображень без тексту: {2}). Повторіть конвертацію з розпізнаванням тексту на зображеннях.",
		"Keine Treffer im durchsuchbaren Text ({1} - nicht durchsuchbare Bildseiten: {2}). Konvertieren Sie erneut mit aktivierter Texterkennung für Bilder.",
		"Nessun risultato nel testo ricercabile ({1} - pagine immagine non ricercabili: {2}). Converti di nuovo con il riconoscimento del testo nelle immagini attivo.",
		"No hay coincidencias en el texto buscable ({1} - páginas de imagen no buscables: {2}). Convierte de nuevo con el reconocimiento de texto en imágenes activado.",
		"Aucun résultat dans le texte recherchable ({1} - pages image non recherchables : {2}). Convertissez à nouveau avec la reconnaissance de texte dans les images activée.",
		"Nenhuma correspondência no texto pesquisável ({1} - páginas de imagem não pesquisáveis: {2}). Converta novamente com o reconhecimento de texto em imagens ativado.",
		"لا توجد نتائج في النص القابل للبحث ({1} - صفحات صور غير قابلة للبحث: {2}). أعد التحويل مع تفعيل التعرف على النص في الصور.",
		"खोजने योग्य पाठ में कोई परिणाम नहीं मिला ({1} - न खोजे जा सकने वाले छवि पृष्ठ: {2})। छवियों में पाठ पहचान चालू करके फिर से रूपांतरित करें।",
		"খোঁজার মতো পাঠে কোনো ফলাফল পাওয়া যায়নি ({1} - খোঁজা যায় না এমন ছবির পৃষ্ঠা: {2})। ছবিতে পাঠ শনাক্তকরণ চালু করে আবার রূপান্তর করুন।",
		"تلاش کے قابل متن میں کوئی نتیجہ نہیں ملا ({1} - ناقابلِ تلاش تصویری صفحات: {2})۔ تصاویر میں متن کی شناخت فعال کر کے دوبارہ تبدیل کریں۔",
		"在可搜索文字中未找到匹配项（{1} - 不可搜索的图片页数：{2}）。请启用图片文字识别后重新转换。")
	Add("Enter text to search", "Введите текст для поиска", "Введіть текст для пошуку", "Suchtext eingeben", "Inserisci il testo da cercare", "Escribe el texto a buscar", "Saisissez le texte à rechercher", "Digite o texto a pesquisar", "أدخل النص للبحث", "खोजने के लिए पाठ दर्ज करें", "খোঁজার পাঠ লিখুন", "تلاش کے لیے متن لکھیں", "输入搜索文字")
	Add("Searching whole book", "Поиск по всей книге", "Пошук в усій книзі", "Suche im ganzen Buch", "Ricerca nel libro intero", "Buscando en todo el libro", "Recherche dans le livre entier", "Pesquisando no livro inteiro", "البحث في الكتاب كله", "पूरी किताब में खोज", "সম্পূর্ণ বইয়ে খোঁজা হচ্ছে", "پوری کتاب میں تلاش", "正在搜索整本书")
	Add("Search index unavailable", "Поисковый индекс недоступен", "Пошуковий індекс недоступний", "Suchindex nicht verfügbar", "Indice di ricerca non disponibile", "Índice de búsqueda no disponible", "Index de recherche indisponible", "Índice de pesquisa indisponível", "فهرس البحث غير متاح", "खोज अनुक्रमणिका उपलब्ध नहीं है", "অনুসন্ধান সূচি অনুপলব্ধ", "تلاش کا اشاریہ دستیاب نہیں", "搜索索引不可用")
	Add("showing first 500", "показаны первые 500", "показано перші 500", "erste 500 angezeigt", "mostrati i primi 500", "se muestran los primeros 500", "500 premiers affichés", "mostrando os primeiros 500", "عرض أول 500", "पहले 500 दिखाए गए", "প্রথম ৫০০ দেখানো হয়েছে", "پہلے 500 دکھائے گئے", "仅显示前 500 个")
	// Paging names are media.previous / media.next qualified with their object, as ICON-SET
	// rule 3 allows ("Previous page"). They never borrow nav.back's word: the Russian "Назад"
	// and the German "Zurück" these links used to read are Back, a different meaning.
	Add("Previous page",
		"Предыдущая страница", "Попередня сторінка", "Vorherige Seite", "Pagina precedente",
		"Página anterior", "Page précédente", "Página anterior",
		"الصفحة السابقة", "पिछला पृष्ठ", "পূর্ববর্তী পৃষ্ঠা", "پچھلا صفحہ", "上一页")

	Add("Next page",
		"Следующая страница", "Наступна сторінка", "Nächste Seite", "Pagina successiva",
		"Página siguiente", "Page suivante", "Próxima página",
		"الصفحة التالية", "अगला पृष्ठ", "পরবর্তী পৃষ্ঠা", "اگلا صفحہ", "下一页")

	// nav.contents. The same words as the extension's ttToc message in every language
	// (tests/iconography_test.go). The Russian "Оглавление" is the record's declared form for a
	// book's table of contents (ICON-SET 0.15); "Содержание" is the vocabulary's word elsewhere.
	Add("Table of contents",
		"Оглавление", "Зміст", "Inhaltsverzeichnis", "Indice", "Índice", "Table des matières",
		"Sumário",
		"المحتويات", "विषय-सूची", "সূচিপত্র", "فہرست", "目录")

	Add("Smaller text",
		"Мельче", "Дрібніше", "Kleinerer Text", "Testo più piccolo", "Texto más pequeño",
		"Texte plus petit", "Texto menor",
		"نص أصغر", "छोटा पाठ", "ছোট লেখা", "چھوٹا متن", "缩小文字")

	Add("Larger text",
		"Крупнее", "Більше", "Größerer Text", "Testo più grande", "Texto más grande",
		"Texte plus grand", "Texto maior",
		"نص أكبر", "बड़ा पाठ", "বড় লেখা", "بڑا متن", "放大文字")

	// view.text-layer's name (ICON-SET 0.15): group tooltip and shared control name.
	Add("Text layer",
		"Текстовый слой", "Текстовий шар", "Textebene", "Livello di testo", "Capa de texto",
		"Calque de texte", "Camada de texto",
		"طبقة النص", "पाठ परत", "লেখার স্তর", "متن کی تہہ", "文字层")

	// Swapping action captions for the OCR text-layer toggle (D2HTML-0338), shared verbatim with
	// the extension's pageOcrHide / pageOcrShow messages.
	Add("Hide text",
		"Скрыть текст", "Сховати текст", "Text ausblenden", "Nascondi il testo", "Ocultar texto",
		"Masquer le texte", "Ocultar texto",
		"إخفاء النص", "पाठ छिपाएँ", "লেখা লুকান", "متن چھپائیں", "隐藏文字")

	Add("Show text",
		"Показать текст", "Показати текст", "Text einblenden", "Mostra il testo", "Mostrar texto",
		"Afficher le texte", "Mostrar texto",
		"إظهار النص", "पाठ दिखाएँ", "লেখা দেখান", "متن دکھائیں", "显示文字")

	Add("Go to page",
		"Перейти к странице", "Перейти до сторінки", "Zu Seite springen",
		"Vai alla pagina", "Ir a la página", "Aller à la page", "Ir para a página",
		"الانتقال إلى صفحة", "पृष्ठ पर जाएँ", "পৃষ্ঠায় যান", "صفحے پر جائیں", "跳转到页面")

	Add("Font",
		"Шрифт", "Шрифт", "Schrift", "Carattere", "Fuente", "Police", "Fonte",
		"الخط", "फ़ॉन्ट", "ফন্ট", "فونٹ", "字体")

	Add("Theme",
		"Тема", "Тема", "Design", "Tema", "Tema", "Thème", "Tema",
		"المظهر", "थीम", "থিম", "تھیم", "主题")

	// The theme choices are words (app.theme's note, ICON-SET): ru and uk name each theme by the
	// record's adjective - Светлая / Сепия / Тёмная / Ночная, Світла / Сепія / Темна / Нічна.
	Add("Light",
		"Светлая", "Світла", "Hell", "Chiaro", "Claro", "Clair", "Claro",
		"فاتح", "हल्का", "উজ্জ্বল", "روشن", "浅色")

	Add("Sepia",
		"Сепия", "Сепія", "Sepia", "Seppia", "Sepia", "Sépia", "Sépia",
		"بني داكن", "सेपिया", "সেপিয়া", "سیپیا", "棕褐色")

	Add("Dark",
		"Тёмная", "Темна", "Dunkel", "Scuro", "Oscuro", "Sombre", "Escuro",
		"داكن", "गहरा", "গাঢ়", "گہرا", "深色")

	Add("Night",
		"Ночная", "Нічна", "Nacht", "Notte", "Noche", "Nuit", "Noite",
		"ليلي", "रात", "রাত", "رات", "夜间")

	Add("Serif",
		"С засечками", "З засічками", "Serif", "Con grazie", "Con serifa", "Serif", "Com serifa",
		"مذيل", "सेरिफ़", "সেরিফ", "سیرف", "衬线")

	Add("Sans",
		"Без засечек", "Без засічок", "Serifenlos", "Senza grazie", "Sin serifa", "Sans serif",
		"Sem serifa",
		"غير مذيل", "सैंस-सेरिफ़", "সান্স-সেরিফ", "بغیر سیرف", "无衬线")

	Add("Mono",
		"Моноширинный", "Моноширинний", "Monospace", "Monospaziato", "Monoespaciado",
		"Monospace", "Monoespaçada",
		"ثابت العرض", "मोनोस्पेस", "মনোস্পেস", "یکساں چوڑائی", "等宽")

	Add("Continue reading",
		"Продолжить чтение", "Продовжити читання", "Weiterlesen", "Continua a leggere",
		"Seguir leyendo", "Continuer la lecture", "Continuar a leitura",
		"متابعة القراءة", "पढ़ना जारी रखें", "পড়া চালিয়ে যান", "پڑھنا جاری رکھیں", "继续阅读")

	Add("Chapters: %d",
		"Глав: %d", "Розділів: %d", "Kapitel: %d", "Capitoli: %d", "Capítulos: %d",
		"Chapitres : %d", "Capítulos: %d",
		"الفصول: %d", "अध्याय: %d", "অধ্যায়: %d", "ابواب: %d", "章节：%d")

	Add("Pages: %d",
		"Страниц: %d", "Сторінок: %d", "Seiten: %d", "Pagine: %d", "Páginas: %d",
		"Pages : %d", "Páginas: %d",
		"الصفحات: %d", "पृष्ठ: %d", "পৃষ্ঠা: %d", "صفحات: %d", "页数：%d")

	// Reading-comfort controls (ticket 59). app.night-mode's name: the quick day/night
	// toggle beside the theme select, whose choices stay words.
	Add("Night mode",
		"Ночной режим", "Нічний режим", "Nachtmodus", "Modalità notte", "Modo nocturno",
		"Mode nuit", "Modo noturno",
		"الوضع الليلي", "नाइट मोड", "নাইট মোড", "نائٹ موڈ", "夜间模式")

	// action.reset qualified by its object (the catalog qualifies by target the same way):
	// the button returns the text size to the shipped default, not every setting.
	Add("Reset text size",
		"Сбросить размер текста", "Скинути розмір тексту", "Textgröße zurücksetzen",
		"Reimposta dimensione testo", "Restablecer el tamaño del texto",
		"Réinitialiser la taille du texte", "Redefinir o tamanho do texto",
		"إعادة تعيين حجم النص", "टेक्स्ट का आकार रीसेट करें", "টেক্সটের আকার রিসেট করুন",
		"ٹیکسٹ کا سائز ری سیٹ کریں", "重置文字大小")

	Add("Line spacing",
		"Межстрочный интервал", "Міжрядковий інтервал", "Zeilenabstand", "Interlinea",
		"Interlineado", "Interligne", "Espaçamento entre linhas",
		"تباعد الأسطر", "पंक्ति अंतराल", "লাইন স্পেসিং", "سطروں کا فاصلہ", "行距")

	Add("Column width",
		"Ширина колонки", "Ширина колонки", "Spaltenbreite", "Larghezza della colonna",
		"Ancho de columna", "Largeur de colonne", "Largura da coluna",
		"عرض العمود", "कॉलम की चौड़ाई", "কলামের প্রস্থ", "کالم کی چوڑائی", "栏宽")

	// The first option of the spacing and width selects: each surface's own shipped measure.
	Add("Default",
		"По умолчанию", "Типово", "Standard", "Predefinito", "Predeterminado",
		"Par défaut", "Padrão",
		"افتراضي", "डिफ़ॉल्ट", "ডিফল্ট", "ڈیفالٹ", "默认")

	// Column width options; they agree with "column" where the language marks gender.
	Add("Narrow",
		"Узкая", "Вузька", "Schmal", "Stretta", "Estrecha", "Étroite", "Estreita",
		"ضيقة", "संकरी", "সরু", "تنگ", "窄")

	Add("Normal",
		"Обычная", "Звичайна", "Normal", "Normale", "Normal", "Normale", "Normal",
		"عادية", "सामान्य", "সাধারণ", "عام", "标准")

	Add("Wide",
		"Широкая", "Широка", "Breit", "Larga", "Ancha", "Large", "Larga",
		"واسعة", "चौड़ी", "চওড়া", "چوڑی", "宽")

	Add("Full width",
		"Во всю ширину", "На всю ширину", "Volle Breite", "A tutta larghezza",
		"Ancho completo", "Pleine largeur", "Largura total",
		"العرض الكامل", "पूरी चौड़ाई", "পুরো প্রস্থ", "مکمل چوڑائی", "全宽")

	// The image-page zoom mode (comics, scans): the page fills the window's width.
	Add("Fit width",
		"По ширине окна", "За шириною вікна", "An Fensterbreite anpassen",
		"Adatta alla larghezza", "Ajustar al ancho", "Ajuster à la largeur",
		"Ajustar à largura",
		"ملاءمة العرض", "चौड़ाई पर फ़िट करें", "প্রস্থে ফিট করুন", "چوڑائی پر فٹ کریں", "适应窗口宽度")

	// The progress bar's accessible name; the readout on hover or focus is its number form.
	Add("Reading progress",
		"Прогресс чтения", "Прогрес читання", "Lesefortschritt", "Avanzamento della lettura",
		"Progreso de lectura", "Progression de la lecture", "Progresso da leitura",
		"تقدم القراءة", "पढ़ने की प्रगति", "পড়ার অগ্রগতি", "پڑھنے کی پیش رفت", "阅读进度")

	// Local bookmarks panel (D2HTML-0222), shared verbatim with the browser extension.
	Add("Bookmarks",
		"Закладки", "Закладки", "Lesezeichen", "Segnalibri",
		"Marcadores", "Signets", "Favoritos",
		"الإشارات المرجعية", "बुकमार्क", "বুকমার্ক", "بک مارکس", "书签")

	Add("Add bookmark",
		"Добавить закладку", "Додати закладку", "Lesezeichen hinzufügen", "Aggiungi segnalibro",
		"Añadir marcador", "Ajouter un signet", "Adicionar favorito",
		"إضافة إشارة مرجعية", "बुकमार्क जोड़ें", "বুকমার্ক যোগ করুন", "بک مارک شامل کریں", "添加书签")

	Add("Bookmark label",
		"Название закладки", "Назва закладки", "Lesezeichenname", "Nome del segnalibro",
		"Nombre del marcador", "Nom du signet", "Nome do favorito",
		"اسم الإشارة المرجعية", "बुकमार्क का नाम", "বুকমার্কের নাম", "بک مارک کا نام", "书签名称")

	Add("No bookmarks in this book yet",
		"В этой книге пока нет закладок", "У цій книзі ще немає закладок", "Noch keine Lesezeichen in diesem Buch",
		"Nessun segnalibro in questo libro", "Aún no hay marcadores en este libro", "Aucun signet dans ce livre pour le moment",
		"Ainda não há favoritos neste livro",
		"لا توجد إشارات مرجعية في هذا الكتاب بعد", "इस किताब में अभी कोई बुकमार्क नहीं है", "এই বইয়ে এখনও কোনো বুকমার্ক নেই",
		"اس کتاب میں ابھی کوئی بک مارک نہیں ہے", "这本书里还没有书签")

	Add("Page {1}",
		"Страница {1}", "Сторінка {1}", "Seite {1}", "Pagina {1}",
		"Página {1}", "Page {1}", "Página {1}",
		"الصفحة {1}", "पृष्ठ {1}", "পৃষ্ঠা {1}", "صفحہ {1}", "第 {1} 页")

	Add("Rename",
		"Переименовать", "Перейменувати", "Umbenennen", "Rinomina",
		"Renombrar", "Renommer", "Renomear",
		"إعادة التسمية", "नाम बदलें", "নাম পরিবর্তন", "نام تبدیل کریں", "重命名")

	Add("Save",
		"Сохранить", "Зберегти", "Speichern", "Salva",
		"Guardar", "Enregistrer", "Salvar",
		"حفظ", "सहेजें", "সংরক্ষণ করুন", "محفوظ کریں", "保存")

	Add("Cancel",
		"Отмена", "Скасувати", "Abbrechen", "Annulla",
		"Cancelar", "Annuler", "Cancelar",
		"إلغاء", "रद्द करें", "বাতিল করুন", "منسوخ کریں", "取消")

	Add("Remove",
		"Удалить", "Видалити", "Entfernen", "Rimuovi",
		"Eliminar", "Supprimer", "Remover",
		"إزالة", "हटाएँ", "সরান", "ہٹائیں", "移除")

	Add("Bookmark saved",
		"Закладка сохранена", "Закладку збережено", "Lesezeichen gespeichert", "Segnalibro salvato",
		"Marcador guardado", "Signet enregistré", "Favorito salvo",
		"تم حفظ الإشارة المرجعية", "बुकमार्क सहेजा गया", "বুকমার্ক সংরক্ষিত হয়েছে", "بک مارک محفوظ ہو گیا", "书签已保存")

	Add("Bookmark renamed",
		"Закладка переименована", "Закладку перейменовано", "Lesezeichen umbenannt", "Segnalibro rinominato",
		"Marcador renombrado", "Signet renommé", "Favorito renomeado",
		"تمت إعادة تسمية الإشارة المرجعية", "बुकमार्क का नाम बदला गया", "বুকমার্কের নাম পরিবর্তন হয়েছে", "بک مارک کا نام بدل گیا", "书签已重命名")

	Add("Bookmark removed",
		"Закладка удалена", "Закладку видалено", "Lesezeichen entfernt", "Segnalibro rimosso",
		"Marcador eliminado", "Signet supprimé", "Favorito removido",
		"تمت إزالة الإشارة المرجعية", "बुकमार्क हटाया गया", "বুকমার্ক সরানো হয়েছে", "بک مارک ہٹا دیا گیا", "书签已移除")

	Add("Could not save bookmark. Browser storage is full or unavailable.",
		"Не удалось сохранить закладку. Хранилище браузера заполнено или недоступно.",
		"Не вдалося зберегти закладку. Сховище браузера заповнене або недоступне.",
		"Das Lesezeichen konnte nicht gespeichert werden. Der Browserspeicher ist voll oder nicht verfügbar.",
		"Impossibile salvare il segnalibro. La memoria del browser è piena o non disponibile.",
		"No se pudo guardar el marcador. El almacenamiento del navegador está lleno o no está disponible.",
		"Impossible d'enregistrer le signet. Le stockage du navigateur est plein ou indisponible.",
		"Não foi possível salvar o favorito. O armazenamento do navegador está cheio ou indisponível.",
		"تعذر حفظ الإشارة المرجعية. مساحة تخزين المتصفح ممتلئة أو غير متاحة.",
		"बुकमार्क सहेजा नहीं जा सका। ब्राउज़र स्टोरेज भरा हुआ है या उपलब्ध नहीं है।",
		"বুকমার্ক সংরক্ষণ করা যায়নি। ব্রাউজার স্টোরেজ পূর্ণ বা অনুপলব্ধ।",
		"بک مارک محفوظ نہیں ہو سکا۔ براؤزر اسٹوریج بھرا ہوا ہے یا دستیاب نہیں۔",
		"无法保存书签。浏览器存储空间已满或不可用。")

	Add("This bookmark's spot moved after re-conversion (saved on page {1}).",
		"Место этой закладки сместилось после повторной конвертации (сохранена на странице {1}).",
		"Місце цієї закладки змістилося після повторної конвертації (збережено на сторінці {1}).",
		"Die Stelle dieses Lesezeichens hat sich nach der erneuten Konvertierung verschoben (gespeichert auf Seite {1}).",
		"La posizione di questo segnalibro è cambiata dopo la riconversione (salvato a pagina {1}).",
		"La posición de este marcador cambió tras volver a convertir (guardado en la página {1}).",
		"L'emplacement de ce signet a changé après la reconversion (enregistré à la page {1}).",
		"A posição deste favorito mudou após a reconversão (salvo na página {1}).",
		"تغير موضع هذه الإشارة المرجعية بعد إعادة التحويل (محفوظة في الصفحة {1}).",
		"पुनः रूपांतरण के बाद इस बुकमार्क का स्थान बदल गया है (पृष्ठ {1} पर सहेजा गया)।",
		"পুনরায় রূপান্তরের পর এই বুকমার্কের স্থান পরিবর্তিত হয়েছে (পৃষ্ঠা {1}-এ সংরক্ষিত)।",
		"دوبارہ تبدیلی کے بعد اس بک مارک کی جگہ بدل گئی ہے (صفحہ {1} پر محفوظ)۔",
		"重新转换后此书签的位置已移动（原保存于第 {1} 页）。")

	Add("Go to page {1}",
		"Перейти на страницу {1}", "Перейти на сторінку {1}", "Zu Seite {1} springen", "Vai a pagina {1}",
		"Ir a la página {1}", "Aller à la page {1}", "Ir para a página {1}",
		"الانتقال إلى الصفحة {1}", "पृष्ठ {1} पर जाएँ", "পৃষ্ঠা {1}-এ যান", "صفحہ {1} پر جائیں", "跳转到第 {1} 页")

	// Collapsible reader toolbar (D2HTML-0284), shared verbatim with the browser extension.
	Add("Hide toolbar",
		"Скрыть панель", "Сховати панель", "Symbolleiste ausblenden", "Nascondi barra degli strumenti",
		"Ocultar barra de herramientas", "Masquer la barre d'outils", "Ocultar barra de ferramentas",
		"إخفاء شريط الأدوات", "टूलबार छिपाएँ", "টুলবার লুকান", "ٹول بار چھپائیں", "隐藏工具栏")

	Add("Show toolbar",
		"Показать панель", "Показати панель", "Symbolleiste einblenden", "Mostra barra degli strumenti",
		"Mostrar barra de herramientas", "Afficher la barre d'outils", "Mostrar barra de ferramentas",
		"إظهار شريط الأدوات", "टूलबार दिखाएँ", "টুলবার দেখান", "ٹول بار دکھائیں", "显示工具栏")

	Add("Missing pages (%d): these pages were unreadable, incomplete, or too large and were skipped.",
		"Пропущенные страницы (%d): эти страницы оказались нечитаемыми, неполными или слишком большими и были пропущены.",
		"Пропущені сторінки (%d): ці сторінки виявилися нечитаними, неповними або занадто великими та були пропущені.",
		"Fehlende Seiten (%d): Diese Seiten waren nicht lesbar, unvollständig oder zu groß und wurden übersprungen.",
		"Pagine mancanti (%d): queste pagine erano illeggibili, incomplete o troppo grandi e sono state saltate.",
		"Páginas faltantes (%d): estas páginas eran ilegibles, incompletas o demasiado grandes y se omitieron.",
		"Pages manquantes (%d) : ces pages étaient illisibles, incomplètes ou trop volumineuses et ont été ignorées.",
		"Páginas ausentes (%d): estas páginas estavam ilegíveis, incompletas ou grandes demais e foram ignoradas.",
		"الصفحات المفقودة (%d): كانت هذه الصفحات غير مقروءة أو غير مكتملة أو كبيرة جدًا وتم تخطيها.",
		"गायब पृष्ठ (%d): ये पृष्ठ अपठनीय, अधूरे या बहुत बड़े थे और छोड़ दिए गए।",
		"বাদ পড়া পৃষ্ঠা (%d): এই পৃষ্ঠাগুলো অপঠনীয়, অসম্পূর্ণ বা খুব বড় ছিল এবং বাদ দেওয়া হয়েছে।",
		"غائب صفحات (%d): یہ صفحات ناقابلِ مطالعہ، نامکمل یا بہت بڑے تھے اور چھوڑ دیے گئے۔",
		"缺失页面（%d）：这些页面无法读取、不完整或过大，已跳过。")
}
