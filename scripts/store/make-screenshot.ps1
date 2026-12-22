<#
.SYNOPSIS
  Generate Microsoft Store listing screenshots (>= 1366x768 PNG) for doc-html-translate.

.DESCRIPTION
  Self-contained and deterministic - needs no real book and writes nothing tracked:
    1. Writes a neutral public-domain sample (Alice in Wonderland) localized to each language.
    2. Converts it with the CLI (no translation, no browser) into a reading view + TOC.
    3. Uses headless Edge to capture the reading view and the table of contents at
       1366x768 into tools/store/*.png (the files you upload to Partner Center).

  Re-run any time; the PNGs are overwritten. The CLI is taken from publishing/msix/staging
  (built by build-msix.ps1) or build/, or pass -Cli to point at a specific exe.

.EXAMPLE
  .\scripts\store\make-screenshot.ps1
#>
param(
    # Path to doc-html-translate.exe. Default: publishing/msix/staging then build/.
    [string]$Cli,
    # Interface languages to capture. Default: all 13 the app ships.
    [string[]]$Language = @("en", "ru", "uk", "de", "it", "es", "fr", "pt", "ar", "hi", "bn", "ur", "zh")
)

$ErrorActionPreference = "Stop"
$RepoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
. (Join-Path $RepoRoot "scripts/lib/filedo-cli.ps1")
$OutDir   = Join-Path $RepoRoot "tools\store"
$WorkDir  = Join-Path $RepoRoot "temp\store-screenshot"

# Partner Center wants its own locale codes, not the app's language codes.
$StoreLocale = @{
    en = "en-us"; ru = "ru"; uk = "uk"; de = "de"; it = "it"; es = "es"; fr = "fr"
    pt = "pt-br"; ar = "ar"; hi = "hi"; bn = "bn"; ur = "ur"; zh = "zh-hans"
}
$RtlLanguages = @("ar", "ur")

# ── locate the CLI ───────────────────────────────────────────
if (-not $Cli) {
    foreach ($c in @(
        (Join-Path $RepoRoot "publishing\msix\staging\doc-html-translate.exe"),
        (Join-Path $RepoRoot "build\doc-html-translate.exe"))) {
        if (Test-Path $c) { $Cli = $c; break }
    }
}
if (-not $Cli -or -not (Test-Path $Cli)) {
    throw "doc-html-translate.exe not found. Build it first (e.g. .\publishing\msix\build-msix.ps1) or pass -Cli."
}

# ── locate Edge ──────────────────────────────────────────────
$Edge = @(
    "$env:ProgramFiles\Microsoft\Edge\Application\msedge.exe",
    "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe"
) | Where-Object { Test-Path $_ } | Select-Object -First 1
if (-not $Edge) { throw "msedge.exe not found (needed for headless capture)." }

# ── localized neutral public-domain samples (long enough to fill the viewport) ──
# Every language gets matching book title and body text so Slot 1 and Slot 2 never mix
# localized UI chrome with English document text (UI_UX.md section 8).
$Samples = @{
    en = @{
        File = "Alice in Wonderland"
        Text = @'
# Alice's Adventures in Wonderland

_by Lewis Carroll_

## Chapter I. Down the Rabbit-Hole

Alice was beginning to get very tired of sitting by her sister on the bank, and of having nothing to do: once or twice she had peeped into the book her sister was reading, but it had no pictures or conversations in it, "and what is the use of a book," thought Alice, "without pictures or conversations?"

So she was considering in her own mind (as well as she could, for the hot day made her feel very sleepy and stupid), whether the pleasure of making a daisy-chain would be worth the trouble of getting up and picking the daisies, when suddenly a White Rabbit with pink eyes ran close by her.

There was nothing so very remarkable in that; nor did Alice think it so very much out of the way to hear the Rabbit say to itself, "Oh dear! Oh dear! I shall be late!" But when the Rabbit actually took a watch out of its waistcoat-pocket, and looked at it, and then hurried on, Alice started to her feet, for it flashed across her mind that she had never before seen a rabbit with either a waistcoat-pocket, or a watch to take out of it, and burning with curiosity, she ran across the field after it, and fortunately was just in time to see it pop down a large rabbit-hole under the hedge.

In another moment down went Alice after it, never once considering how in the world she was to get out again.

The rabbit-hole went straight on like a tunnel for some way, and then dipped suddenly down, so suddenly that Alice had not a moment to think about stopping herself before she found herself falling down a very deep well.

Either the well was very deep, or she fell very slowly, for she had plenty of time as she went down to look about her and to wonder what was going to happen next. First, she tried to look down and make out what she was coming to, but it was too dark to see anything; then she looked at the sides of the well, and noticed that they were filled with cupboards and book-shelves: here and there she saw maps and pictures hung upon pegs.

She took down a jar from one of the shelves as she passed; it was labelled "ORANGE MARMALADE," but to her great disappointment it was empty: she did not like to drop the jar for fear of killing somebody underneath, so managed to put it into one of the cupboards as she fell past it.

"Well!" thought Alice to herself, "after such a fall as this, I shall think nothing of tumbling down stairs! How brave they'll all think me at home! Why, I wouldn't say anything about it, even if I fell off the top of the house!" (Which was very likely true.)

## Chapter II. The Pool of Tears

"Curiouser and curiouser!" cried Alice (she was so much surprised, that for the moment she quite forgot how to speak good English); "now I'm opening out like the largest telescope that ever was! Good-bye, feet!" (for when she looked down at her feet, they seemed to be almost out of sight, they were getting so far off).

"Oh, my poor little feet, I wonder who will put on your shoes and stockings for you now, dears? I'm sure I shan't be able! I shall be a great deal too far off to trouble myself about you: you must manage the best way you can; but I must be kind to them," thought Alice, "or perhaps they won't walk the way I want to go!"

## Chapter III. A Caucus-Race and a Long Tale

They were indeed a queer-looking party that assembled on the bank - the birds with draggled feathers, the animals with their fur clinging close to them, and all dripping wet, cross, and uncomfortable.

The first question of course was, how to get dry again: they had a consultation about this, and after a few minutes it seemed quite natural to Alice to find herself talking familiarly with them, as if she had known them all her life.
'@
    }
    ru = @{
        File = "Алиса в Стране чудес"
        Text = @'
# Приключения Алисы в Стране чудес

_Льюис Кэрролл_

## Глава I. Вниз по кроличьей норе

Алисе надоело сидеть с сестрой без дела на берегу реки; разок-другой она заглянула в книжку, которую читала сестра, но там не было ни картинок, ни разговоров. "Что толку в книжке, - подумала Алиса, - если в ней нет ни картинок, ни разговоров?"

Она сидела и размышляла (как могла, потому что от жары её совсем разморило), стоит ли сплести венок из маргариток или лень вставать и их собирать, как вдруг мимо неё пробежал Белый Кролик с розовыми глазами.

В этом, конечно, не было ничего особенно удивительного; не слишком удивило Алису и то, что Кролик пробормотал себе под нос: "Ах, боже мой, боже мой! Я опоздаю!" Но когда он вытащил часы из жилетного кармана и, взглянув на них, поспешил дальше, Алиса вскочила на ноги. Тут её осенило, что прежде она никогда не видела кроликов с жилетным карманом, а тем более с часами. Сгорая от любопытства, она бросилась за ним через поле и как раз успела заметить, как он нырнул в большую кроличью нору под изгородью.

В тот же миг Алиса юркнула следом, даже не подумав, как она будет оттуда выбираться.

Нора сначала шла прямо, как тоннель, а потом вдруг резко обрывалась вниз - так неожиданно, что Алиса не успела и подумать об остановке, как уже летела в какой-то очень глубокий колодец.

То ли колодец был и вправду очень глубоким, то ли падала она очень медленно, только времени у неё хватило с избытком, чтобы оглядеться по сторонам и поразмыслить, что же будет дальше. Сначала она попыталась разглядеть, куда летит, но внизу было слишком темно; тогда она принялась рассматривать стенки колодца и заметила, что они уставлены шкафами и книжными полками. Кое-где на гвоздях висели карты и картинки.

Пролетая мимо одной полки, она сняла банку с надписью "АПЕЛЬСИНОВЫЙ МАРМЕЛАД", но, к её великому разочарованию, банка оказалась пуста. Бросить её вниз Алиса побоялась - вдруг она убьёт кого-нибудь внизу - и умудрилась поставить её в один из шкафов на лету.

"Ну и ну! - подумала Алиса. - После такого падения мне уже нипочём кубарем скатиться с лестницы! Вот дома удивятся, какая я смелая! Да я бы слова не сказала, даже если бы свалилась с крыши!" (Что, пожалуй, было чистой правдой.)

## Глава II. Слёзы рекой

"Всё страньше и страньше! - воскликнула Алиса (от изумления она на миг совсем разучилась говорить правильно). - Я растягиваюсь, точно самая большая подзорная труба на свете! Прощайте, ноги!" (Глядя вниз, она почти не видела их - так далеко они уехали.)

"Ах, бедные мои ножки, кто же теперь будет надевать вам башмачки и чулочки, милые? Я точно не смогу! Я буду так далеко, что мне не до вас - уж справляйтесь сами как-нибудь; но надо быть к ним доброй, - подумала Алиса, - а не то они ещё откажутся идти, куда мне нужно!"

## Глава III. Бег по кругу и длинный рассказ

На берегу собралась престранная компания: птицы с растрёпанными перьями, звери с прилипшей к телу шерстью - все промокшие до нитки, сердитые и несчастные.

Первым делом, разумеется, решили обсудить, как бы им поскорее обсохнуть; за этим совещанием Алиса через пару минут уже разговаривала с ними запросто, словно знала их всю жизнь.
'@
    }
    uk = @{
        File = "Аліса в Країні чудес"
        Text = @'
# Пригоди Аліси в Країні чудес

_Льюїс Керролл_

## Розділ I. Вниз кролячою норою

Алісі страшенно набридло сидіти на березі біля сестри й нічого не робити. Раз чи два вона заглянула до книжки, яку читала сестра, але там не було ні малюнків, ні розмов. "І навіщо взагалі книжка, - подумала Аліса, - якщо в ній немає ні малюнків, ні розмов?"

Тож вона міркувала собі (як тільки могла, бо в спеку їй страшенно хотілося спати), чи варто сплести віночок із маргариток, чи краще не вставати й не збирати їх, аж раптом повз неї пробіг Білий Кролик із рожевими очима.

У цьому не було нічого надзвичайного; не надто здивувало Алісу й те, що Кролик буркнув собі під ніс: "Ой лишенько! Ой лишенько! Я спізнюся!" Але коли він справді дістав годинник із кишеньки жилета, глянув на нього й поквапився далі, Аліса схопилася на ноги. Їй майнула думка, що раніше вона ніколи не бачила кролика з жилетною кишенькою, а тим більше з годинником у ній. Палаючи цікавістю, вона побігла за ним через поле й саме встигла побачити, як він шмигнув у велику кролячу нору під живоплотом.

За мить Аліса пірнула слідом, навіть не подумавши, як вона вибереться назад.

Нора спершу йшла прямо, мов тунель, а потім раптом різко пішла вниз - так несподівано, що Аліса не встигла й подумати про зупинку, як уже летіла в дуже глибокий колодязь.

Чи то колодязь був надто глибокий, чи падала вона дуже повільно, але часу роздивитися довкола й подумати, що буде далі, у неї вистачало. Спершу вона спробувала глянути вниз, куди падає, проте там було надто темно; тоді вона роздивилася стіни колодязя й помітила, що вони заставлені шафами та книжковими полицями. Де-не-де на кілочках висіли мапи й картинки.

Пролітаючи повз полицю, вона зняла банку з написом "АПЕЛЬСИНОВИЙ МАРМЕЛАД", але, на превеликий жаль, та виявилася порожньою. Кидати банку вниз Аліса побоялася - аби когось там не вбити - і якось примудрилася поставити її до однієї із шаф на льоту.

"От так-так! - подумала Аліса. - Після такого падіння мені вже байдуже, навіть якщо скочуся зі сходів! От удома здивуються, яка я смілива! Та я б і слова не сказала, навіть якби впала з самого даху!" (Що, ймовірно, було щирою правдою.)

## Розділ II. Озеро сліз

"Дедалі дивніше й дивніше! - вигукнула Аліса (від подиву вона на мить геть забула, як правильно говорити). - Я розтягуюся, немов найбільша підзорна труба на світі! Прощавайте, ноги!" (Бо коли вона глянула вниз, ті здавалися вже майже невидимими - так далеко від'їхали.)

"Ой, бідні мої ніжки, хто ж тепер взуватиме вам черевички й панчішки? Я точно не зможу! Я буду так далеко, що не зможу про вас подбати - якось уже самі собі дайте раду; але треба бути до них доброю, - подумала Аліса, - бо ще не схочуть іти туди, куди мені потрібно!"

## Розділ III. Галасливі перегони і довга оповідка

На березі зібралося справді чудернацьке товариство: птахи зі скуйовдженим пір'ям, звірята з мокрою шерстю - усі промоклі до нитки, сердиті й нещасні.

Першим питанням, звісно, було, як знову висохнути: вони влаштували нараду, і вже за кілька хвилин Алісі здавалося зовсім природним невимушено з ними розмовляти, наче вона знала їх усе життя.
'@
    }
    de = @{
        File = "Alice im Wunderland"
        Text = @'
# Alices Abenteuer im Wunderland

_von Lewis Carroll_

## Kapitel I. Hinunter in den Kaninchenbau

Alice fing an, sich schrecklich zu langweilen, weil sie neben ihrer Schwester am Ufer saß und nichts zu tun hatte: ein- oder zweimal hatte sie in das Buch geguckt, das ihre Schwester las, aber es waren weder Bilder noch Gespräche darin. "Und was nützt ein Buch", dachte Alice, "ohne Bilder und Gespräche?"

So überlegte sie sich (so gut es ging, denn an dem heißen Tag war sie ganz schläfrig), ob das Vergnügen, ein Gänseblümchenkettchen zu flechten, die Mühe wert wäre, aufzustehen und die Blumen zu pflücken, als plötzlich ein Weißes Kaninchen mit rosa Augen dicht an ihr vorbeilief.

Daran war nichts besonders Bemerkenswertes; und Alice fand es auch gar nicht so seltsam, das Kaninchen vor sich hin murmeln zu hören: "O weh! O weh! Ich komme zu spät!" Aber als das Kaninchen wirklich eine Uhr aus der Westentasche zog, darauf sah und dann weiterhastete, sprang Alice auf, denn ihr fiel ein, dass sie noch nie ein Kaninchen mit einer Westentasche oder gar einer Uhr gesehen hatte. Vor Neugier brennend lief sie ihm über die Wiese nach und sah es gerade noch in einen großen Kaninchenbau unter der Hecke schlüpfen.

Im nächsten Augenblick sprang Alice ihm nach, ohne auch nur einmal zu bedenken, wie sie je wieder herauskommen sollte.

Der Bau ging eine Strecke weit geradeaus wie ein Tunnel und fiel dann plötzlich senkrecht ab - so plötzlich, dass Alice nicht einmal Zeit hatte, an das Anhalten zu denken, bevor sie in einen sehr tiefen Brunnen fiel.

Entweder war der Brunnen sehr tief oder sie fiel sehr langsam, denn sie hatte unterwegs reichlich Zeit, sich umzusehen und zu fragen, was als Nächstes geschehen würde. Zuerst versuchte sie hinunterzuschauen, doch dort war es zu dunkel; dann betrachtete sie die Wände und sah, dass sie voller Schränke und Bücherregale waren: hin und wieder hingen Landkarten und Bilder an Haken.

Im Vorbeifallen nahm sie ein Glas von einem Regal; darauf stand "ORANGENMARMELADE", doch zu ihrer großen Enttäuschung war es leer. Sie mochte es nicht fallen lassen, um niemanden unten zu verletzen, und stellte es geschickt in einen der Schränke.

"Na ja", dachte Alice, "nach so einem Sturz macht mir das Treppenfallen nichts mehr aus! Wie tapfer mich zu Hause alle finden werden!"

## Kapitel II. Der Tränenpfuhl

"Immer sonderbarer und sonderbarer!" rief Alice vor Staunen aus. "Jetzt fahre ich auseinander wie das größte Fernrohr der Welt! Lebt wohl, ihr Füße!"

"Oh, meine armen kleinen Füße, wer zieht euch jetzt eure Schuhe und Strümpfe an? Ich werde viel zu weit weg sein, um mich um euch zu kümmern."

## Kapitel III. Ein Parteirennen und eine lange Geschichte

Es war wirklich eine merkwürdige Gesellschaft, die sich am Ufer versammelte: Vögel mit zerzausten Federn, Tiere mit verklebtem Fell, alle durchnässt und übellaunig.

Die erste Frage war natürlich, wie man wieder trocken werden könnte; schon nach wenigen Minuten plauderte Alice mit ihnen, als kenne sie sie seit Jahren.
'@
    }
    it = @{
        File = "Alice nel Paese delle Meraviglie"
        Text = @'
# Le avventure di Alice nel Paese delle Meraviglie

_di Lewis Carroll_

## Capitolo I. Giù nella tana del Coniglio

Alice cominciava a sentirsi davvero stanca di stare seduta accanto alla sorella sulla riva e di non avere nulla da fare: una o due volte aveva sbirciato nel libro che stava leggendo la sorella, ma non c'erano né figure né dialoghi. "E a cosa serve un libro", pensò Alice, "senza figure né dialoghi?"

Così stava riflettendo tra sé (come poteva, perché la giornata calda le metteva gran sonno), se valesse la pena alzarsi a raccogliere margherite per farne una coroncina, quando all'improvviso le passò accanto un Coniglio Bianco dagli occhi rosa.

In questo non c'era nulla di straordinario; né Alice trovò poi così strano sentirlo mormorare: "Oh, cielo! Oh, cielo! Farò tardi!" Ma quando il Coniglio tirò davvero fuori un orologio dal taschino del panciotto, lo guardò e riprese a correre, Alice balzò in piedi: non aveva mai visto prima un coniglio con un panciotto né con un orologio. Accesa di curiosità, lo seguì attraverso il prato e fece appena in tempo a vederlo sparire in una grande tana sotto la siepe.

Un attimo dopo Alice ci si infilò dietro, senza chiedersi minimamente come avrebbe fatto a uscirne.

La tana proseguì dritta come una galleria per un buon tratto, poi scese bruscamente, così all'improvviso che Alice non ebbe nemmeno il tempo di fermarsi prima di ritrovarsi a cadere in un pozzo profondissimo.

O il pozzo era davvero molto profondo, o lei cadeva molto lentamente, perché ebbe tutto il tempo di guardarsi attorno e chiedersi cosa sarebbe successo poi. Prima provò a guardare in basso, ma era troppo buio; poi osservò le pareti del pozzo e notò che erano piene di credenze e scaffali: qua e là c'erano carte geografiche e quadri appesi a dei pioli.

Passando, prese un barattolo dallo scaffale; c'era scritto "MARMELLATA D'ARANCE", ma con sua grande delusione era vuoto. Non volle lasciarlo cadere per paura di colpire qualcuno sotto, così riuscì a riporlo in una credenza mentre continuava a scendere.

"Bene", pensò Alice, "dopo una caduta del genere non mi spaventerà certo rotolare giù per le scale! Come mi troveranno coraggiosa a casa!"

## Capitolo II. Lo stagno di lacrime

"Sempre più strano!" gridò Alice, sorpresa al punto da dimenticare quasi come si parla bene. "Mi sto allungando come il più grande cannocchiale che sia mai esistito! Addio, piedi!"

"Oh, poveri i miei piedini, chissà chi vi metterà le scarpe e le calze adesso? Sarò troppo lontana per occuparmi di voi."

## Capitolo III. Una gara bislacca e una lunga storia

Era davvero una strana compagnia quella che si radunò sulla riva: uccelli con le penne arruffate, animali con il pelo bagnato, tutti fradici e di cattivo umore.

La prima domanda fu naturalmente come asciugarsi; dopo pochi minuti Alice parlava già con loro come se li conoscesse da tutta la vita.
'@
    }
    es = @{
        File = "Alicia en el País de las Maravillas"
        Text = @'
# Las aventuras de Alicia en el País de las Maravillas

_por Lewis Carroll_

## Capítulo I. En la madriguera del Conejo

Alicia empezaba a cansarse de estar sentada junto a su hermana en la orilla del río sin tener nada que hacer: una o dos veces había mirado el libro que leía su hermana, pero no tenía dibujos ni diálogos. "¿Y de qué sirve un libro", pensó Alicia, "sin dibujos ni diálogos?"

Así que estaba pensando (como podía, porque el calor le daba mucho sueño) si valdría la pena levantarse a recoger margaritas para hacer una guirnalda, cuando de pronto pasó corriendo muy cerca de ella un Conejo Blanco de ojos rosados.

No había nada tan extraordinario en aquello; tampoco le pareció raro oír al Conejo decirse: "¡Ay, ay! ¡Voy a llegar tarde!" Pero cuando el Conejo sacó un reloj del bolsillo del chaleco, lo miró y siguió corriendo apresurado, Alicia se puso en pie de un salto, pues comprendió que nunca antes había visto un conejo con chaleco ni reloj. Llena de curiosidad, corrió tras él por el campo y llegó justo a tiempo de verlo desaparecer por una gran madriguera bajo el seto.

Al instante Alicia se metió detrás, sin pararse a pensar cómo saldría luego de allí.

La madriguera seguía recta como un túnel durante un trecho y luego bajó de repente, tan bruscamente que Alicia no tuvo tiempo de detenerse antes de encontrarse cayendo por un pozo muy profundo.

O el pozo era muy profundo o ella caía muy despacio, porque tuvo tiempo de sobra para mirar alrededor y preguntarse qué ocurriría después. Primero intentó mirar hacia abajo, pero estaba demasiado oscuro; luego observó las paredes del pozo y notó que estaban llenas de alacenas y estanterías, con mapas y cuadros colgados de clavos.

Al pasar tomó un frasco de un estante; la etiqueta decía "MERMELADA DE NARANJA", pero para su desilusión estaba vacío. No quiso soltarlo por miedo a herir a alguien abajo, así que se las arregló para dejarlo en una alacena mientras seguía cayendo.

"¡Bueno!", pensó Alicia, "después de una caída así no me asustará nada rodar por las escaleras. ¡Qué valiente me creerán en casa!"

## Capítulo II. El charco de lágrimas

"¡Más y más raro!" exclamó Alicia, tan sorprendida que por un momento olvidó hablar con corrección. "¡Ahora me estoy estirando como el telescopio más grande del mundo! ¡Adiós, pies!"

"¡Oh, pobres piecitos míos! ¿Quién os pondrá ahora los zapatos y las medias? Estaré demasiado lejos para ocuparme de vosotros."

## Capítulo III. Una carrera loca y una larga historia

Era en verdad una extraña reunión la que se juntó en la orilla: aves con las plumas revueltas, animales con el pelaje pegado al cuerpo, todos empapados y de mal humor.

La primera cuestión fue, por supuesto, cómo secarse; al cabo de unos minutos a Alicia le parecía lo más natural charlar con todos como si los conociera de siempre.
'@
    }
    fr = @{
        File = "Alice au pays des merveilles"
        Text = @'
# Les Aventures d'Alice au pays des merveilles

_par Lewis Carroll_

## Chapitre I. Descente dans le terrier du lapin

Alice commençait à trouver fort ennuyeux de rester assise sur la berge à côté de sa sœur, sans rien faire : une ou deux fois, elle avait jeté un coup d'œil dans le livre que lisait sa sœur, mais il n'y avait ni images ni dialogues. « À quoi bon un livre, pensait Alice, sans images ni dialogues ? »

Elle se demandait donc (du mieux qu'elle pouvait, car la chaleur la rendait toute somnolente) si le plaisir de tresser une couronne de pâquerettes valait la peine de se lever et d'aller les cueillir, lorsqu'un Lapin Blanc aux yeux roses passa tout près d'elle en courant.

Il n'y avait rien là de très extraordinaire ; Alice ne trouva même pas si étrange d'entendre le Lapin murmurer : « Oh ! là là ! Je vais être en retard ! » Mais lorsqu'il tira une montre de la poche de son gilet, la consulta, puis reprit sa course, Alice bondit sur ses pieds : jamais encore elle n'avait vu un lapin avec une poche de gilet, ni une montre à en sortir. Brûlant de curiosité, elle courut à travers le champ derrière lui et arriva juste à temps pour le voir s'engouffrer dans un grand terrier sous la haie.

Un instant plus tard, Alice s'y précipita à sa suite, sans même se demander comment elle pourrait en ressortir.

Le terrier fila d'abord tout droit comme un tunnel, puis plongea soudain si brusquement qu'Alice n'eut pas le temps de songer à s'arrêter avant de se retrouver à tomber dans un puits très profond.

Soit le puits était très profond, soit elle tombait très lentement, car elle eut tout le loisir de regarder autour d'elle et de se demander ce qui allait arriver. Elle essaya d'abord de voir en bas, mais il faisait trop sombre ; elle observa alors les parois du puits et remarqua qu'elles étaient garnies de placards et d'étagères, avec çà et là des cartes et des tableaux suspendus.

Au passage, elle prit un pot sur une étagère : il portait l'étiquette « MARMELADE D'ORANGE », mais à sa grande déception il était vide. Elle n'osa pas le laisser tomber de peur de blesser quelqu'un plus bas et réussit à le poser dans un placard tout en tombant.

« Eh bien ! se dit Alice, après une chute pareille, dégringoler l'escalier ne me fera plus peur ! Comme on me trouvera courageuse à la maison ! »

## Chapitre II. La mare aux larmes

« De plus en plus étrange ! » s'écria Alice, si surprise qu'elle en oublia un instant ses bonnes manières. « Je m'allonge comme la plus grande longue-vue du monde ! Adieu, mes pieds ! »

« Oh ! mes pauvres petits pieds, qui vous mettra vos souliers et vos bas maintenant ? Je serai bien trop loin pour m'occuper de vous. »

## Chapitre III. Une course folle et une longue histoire

C'était une bien drôle d'assemblée qui se retrouva sur la berge : des oiseaux aux plumes ébouriffées, des animaux au pelage trempé, tous mouillés et maussades.

La première question fut naturellement de savoir comment sécher ; au bout de quelques minutes, Alice bavardait avec eux comme si elle les connaissait depuis toujours.
'@
    }
    pt = @{
        File = "Alice no País das Maravilhas"
        Text = @'
# As Aventuras de Alice no País das Maravilhas

_por Lewis Carroll_

## Capítulo I. Na toca do Coelho

Alice começava a ficar muito cansada de estar sentada à beira do rio junto da irmã, sem ter nada para fazer: uma ou duas vezes espiou o livro que a irmã lia, mas não havia figuras nem diálogos nele. "E para que serve um livro", pensou Alice, "sem figuras nem diálogos?"

Então ficou pensando consigo mesma (como podia, pois o dia quente a deixava com bastante sono) se valeria a pena levantar-se para colher margaridas e fazer uma coroa, quando de repente passou correndo bem perto dela um Coelho Branco de olhos cor-de-rosa.

Não havia nada de muito extraordinário nisso; nem Alice achou tão estranho ouvir o Coelho murmurar: "Ai de mim! Ai de mim! Vou me atrasar!" Mas quando o Coelho realmente tirou um relógio do bolso do colete, olhou para ele e seguiu correndo apressado, Alice deu um salto: nunca vira um coelho com colete nem com relógio. Cheia de curiosidade, correu atrás dele pelo campo e chegou bem a tempo de vê-lo entrar numa grande toca sob a cerca viva.

No instante seguinte Alice desceu atrás dele, sem pensar em como haveria de sair depois.

A toca seguiu reta como um túnel por um bom trecho e então desceu bruscamente, tão de repente que Alice não teve tempo de parar antes de perceber que caía em um poço muito profundo.

Ou o poço era fundo demais, ou ela caía bem devagar, pois teve bastante tempo para olhar em volta e imaginar o que aconteceria a seguir. Primeiro tentou ver lá embaixo, mas estava escuro demais; depois reparou nas paredes do poço, cheias de armários e estantes com mapas e quadros pendurados em pinos.

Ao passar, apanhou um pote de uma prateleira; o rótulo dizia "GELEIA DE LARANJA", mas para sua decepção estava vazio. Não quis deixá-lo cair com medo de machucar alguém lá embaixo e conseguiu guardá-lo num armário enquanto caía.

"Ora!", pensou Alice, "depois de uma queda dessas, não vou achar nada de mais rolar escada abaixo! Como vão me achar corajosa em casa!"

## Capítulo II. A poça de lágrimas

"Mais e mais estranho!" gritou Alice, tão espantada que quase esqueceu como falar direito. "Estou me esticando como a maior luneta que já existiu! Adeus, pés!"

"Oh, meus pobres pezinhos, quem vai calçar os sapatos e as meias em vocês agora? Vou estar longe demais para cuidar de vocês."

## Capítulo III. Uma corrida maluca e uma longa história

Era mesmo uma turma bem estranha a que se reuniu na margem: aves com as penas desgrenhadas, animais com o pelo molhado, todos encharcados e mal-humorados.

A primeira pergunta foi, claro, como secar; depois de alguns minutos, já parecia natural para Alice conversar com todos como se os conhecesse a vida inteira.
'@
    }
    ar = @{
        File = "أليس في بلاد العجائب"
        Text = @'
# مغامرات أليس في بلاد العجائب

_تأليف لويس كارول_

## الفصل الأول. في جحر الأرنب

بدأت أليس تشعر بملل شديد من الجلوس بجانب أختها على الضفة دون أن تجد ما تفعله: لقد اختلست النظر مرة أو مرتين إلى الكتاب الذي كانت تقرؤه أختها، لكنه لم يحتو على صور ولا حوارات، وفكرت أليس: "وما فائدة كتاب بلا صور ولا حوارات؟"

فأخذت تفكر في نفسها (بقدر ما استطاعت، إذ جعلها الجو الحار تشعر بالنعاس) هل يستحق سرور صنع إكليل من الأقحوان عناء النهوض وقطف الزهور، وإذا بأرنب أبيض ذي عينين ورديتين يركض بالقرب منها فجأة.

لم يكن في ذلك شيء غريب للغاية؛ ولم تجد أليس غرابة كبيرة في سماع الأرنب يقول لنفسه: "يا إلهي! يا إلهي! سأتأخر!" لكن عندما أخرج الأرنب ساعة من جيب سترته ونظر إليها ثم أسرع في طريقه، نهضت أليس واقفة، إذ تذكرت أنها لم تر قط أرنبا يرتدي سترة أو يحمل ساعة. فركضت خلفه عبر الحقل بدافع الفضول، ووصلت في الوقت المناسب لترى دخوله في جحر كبير تحت السياج.

وفي اللحظة التالية قفزت أليس وراءه، دون أن تفكر مرة واحدة كيف ستخرج منه مجددا.

امتد الجحر مستقيما مثل نفق لبعض المسافة، ثم انحدر فجأة، وبسرعة لم تترك لأليس لحظة لتتوقف قبل أن تجد نفسها تهوي في بئر عميقة جدا.

إما أن البئر كانت عميقة جدا أو أنها كانت تسقط ببطء شديد، فقد كان لديها متسع من الوقت لتتلفت حولها وتتساءل عما سيحدث بعد ذلك. حاولت أولا أن تنظر إلى الأسفل، لكن المكان كان مظلما جدا؛ ثم تفحصت جدران البئر فرأت أنها مليئة بالخزائن وأرفف الكتب والخرائط واللوحات المعلقة.

التقطت أثناء مرورها برطمانا من أحد الأرفف كتب عليه "مربى البرتقال"، لكنه كان فارغا مما خيب أملها. ولم ترغب في إسقاطه خوفا من أن يؤذي أحدا في الأسفل، فوضعته في إحدى الخزائن وهي تهوي.

فكرت أليس: "بعد سقوط كهذا لن أخاف أبدا من التدحرج على الدرج! كم سيظنونني شجاعة في المنزل!"

## الفصل الثاني. بركة الدموع

صاحت أليس بدهشة بالغة: "غريب وأغرب! ها أنا أستطيل مثل أكبر تلسكوب على الإطلاق! وداعا أيتها القدمان!"

"يا مسكينتين قدماي الصغيرتان، من سيلبس كما الحذاء والجورب الآن؟ سأكون بعيدة جدا عن الاعتناء بكما."

## الفصل الثالث. سباق غريب وقصة طويلة

كان الجمع الذي احتشد على الضفة غريب المظهر حقا: طيور ريشها مبعثر، وحيوانات فروها مبتل ملتصق بها، والجميع غارقون في الماء ومنزعجون.

وكان السؤال الأول بالطبع هو كيف يجففون أنفسهم؛ وبعد دقائق قليلة بدا لأليس أمرا طبيعيا تماما أن تتحدث إليهم كما لو كانت تعرفهم طوال حياتها.
'@
    }
    hi = @{
        File = "एलिस इन वंडरलैंड"
        Text = @'
# एलिस के अद्भुत कारनामे

_लुईस कैरोल_

## अध्याय 1. खरगोश के बिल में

एलिस अपनी बहन के पास नदी किनारे बैठे-बैठे और कुछ न करने से बहुत ऊबने लगी थी। एक-दो बार उसने अपनी बहन की किताब में झाँका, पर उसमें न तो चित्र थे और न ही बातचीत। "ऐसी किताब का क्या फायदा," एलिस ने सोचा, "जिसमें न चित्र हों न बातचीत?"

इसलिए वह अपने मन में सोच ही रही थी (जितना गर्मी और नींद में सोच सकती थी) कि क्या डेज़ी के फूलों की माला बनाने के लिए उठना ठीक रहेगा, तभी अचानक गुलाबी आँखों वाला एक सफ़ेद खरगोश उसके पास से दौड़ता हुआ निकला।

इसमें कुछ ख़ास अजीब नहीं था; न ही एलिस को यह सुनकर ज़्यादा हैरानी हुई कि खरगोश अपने आप से कह रहा था, "ओह! मैं देर हो जाऊँगा!" पर जब खरगोश ने सचमुच अपनी जैकेट की जेब से घड़ी निकाली, उसे देखा और फिर तेज़ी से भागा, तो एलिस झटपट खड़ी हो गई। उसने पहले कभी जैकेट या घड़ी वाला खरगोश नहीं देखा था। जिज्ञासा से भरी वह उसके पीछे मैदान में दौड़ी और उसने उसे झाड़ी के नीचे एक बड़े बिल में घुसते देख लिया।

अगले ही पल एलिस भी उसके पीछे कूद पड़ी, यह सोचे बिना कि वह बाहर कैसे निकलेगी।

बिल कुछ दूर तक सुरंग की तरह सीधा गया और फिर अचानक नीचे झुक गया - इतनी तेज़ी से कि एलिस को रुकने का मौका तक न मिला और वह एक बहुत गहरे कुएँ में गिरने लगी।

या तो कुआँ बहुत गहरा था या वह बहुत धीरे गिर रही थी, क्योंकि उसे चारों तरफ़ देखने और सोचने का भरपूर समय मिला कि आगे क्या होगा। पहले उसने नीचे देखा, पर वहाँ बहुत अँधेरा था; फिर उसने दीवारों की तरफ़ देखा, जो अलमारियों और किताबों के ताकों से भरी हुई थीं, और जगह-जगह नक्शे और तस्वीरें टँगी थीं।

गुज़रते हुए उसने एक ताक से डिब्बा उतारा जिस पर "संतरे का मुरब्बा" लिखा था, पर निराशा की बात थी कि वह ख़ाली था। नीचे किसी को चोट न लगे, इसलिए उसने डिब्बा गिराने के बजाय नीचे गिरते-गिरते एक अलमारी में रख दिया।

"वाह!" एलिस ने सोचा, "ऐसे गिरने के बाद सीढ़ियों से लुढ़कना तो मेरे लिए कुछ भी नहीं रहेगा! घर पर सब मुझे कितना बहादुर मानेंगे!"

## अध्याय 2. आँसुओं का तालाब

"अजीब से भी अजीब!" एलिस चकित होकर चिल्लाई। "मैं तो दुनिया की सबसे बड़ी दूरबीन की तरह लंबी होती जा रही हूँ! अलविदा, पैरों!"

"ओह, मेरे बेचारे छोटे पैर, अब तुम्हें जूते-मोज़े कौन पहनाएगा? मैं तो तुमसे बहुत दूर रहूँगी।"

## अध्याय 3. एक अनोखी दौड़ और लंबी कहानी

किनारे पर सचमुच एक अजीब-सी भीड़ जमा हो गई थी: भीगे पंखों वाले पक्षी और चिपके बालों वाले जानवर, सभी तरबतर और चिड़चिड़े थे।

पहला सवाल यही था कि दोबारा सूखा कैसे जाए; कुछ ही मिनटों में एलिस उनसे ऐसे घुल-मिलकर बातें कर रही थी जैसे उन्हें ज़िंदगी भर से जानती हो।
'@
    }
    bn = @{
        File = "অ্যালিসের আশ্চর্য জগৎ"
        Text = @'
# আশ্চর্য দেশে অ্যালিস

_লুইস ক্যারল_

## অধ্যায় ১. খরগোশের গর্তে

নদীর ধারে দিদির পাশে চুপচাপ বসে থাকতে থাকতে অ্যালিস খুব ক্লান্ত হয়ে পড়েছিল। এক-দুবার সে দিদির বইয়ের পাতায় উঁকি দিয়েছিল, কিন্তু তাতে কোনো ছবিও ছিল না, কথাবার্তাও ছিল না। "ছবি আর কথাবার্তা ছাড়া বইয়ের আর কী মানে হয়?" অ্যালিস ভাবল।

গরমের দিনে ঘুম-ঘুম ভাবের মধ্যে সে ভাবছিল, উঠে গিয়ে ডেইজি ফুলের মালা গাঁথবে কি না, ঠিক তখনই গোলাপি চোখের একটা সাদা খরগোশ তার খুব কাছ দিয়ে দৌড়ে গেল।

এতে তেমন আশ্চর্যের কিছু ছিল না; খরগোশটি নিজেকে উদ্দেশ্য করে "হায় রে! আমার দেরি হয়ে যাবে!" বলছে শুনেও অ্যালিস খুব অবাক হয়নি। কিন্তু খরগোশটি যখন সত্যিই কোটের পকেট থেকে একটা ঘড়ি বের করে দেখল আর তাড়াতাড়ি দৌড়াল, তখন অ্যালিস লাফিয়ে উঠল। এর আগে কখনো সে কোটের পকেট বা ঘড়িওয়ালা খরগোশ দেখেনি। কৌতূহলে ছুটে গিয়ে সে দেখল খরগোশটি ঝোপের নিচে একটা বড় গর্তে ঢুকে পড়ল।

পরের মুহূর্তেই অ্যালিসও তার পিছু পিছু ঝাঁপ দিল, একবারও ভাবল না যে পরে বেরোবে কী করে।

গর্তটা খানিকটা দূর সুড়ঙ্গের মতো সোজা গিয়ে হঠাৎ নিচে নেমে গেল - এত হঠাৎ যে থামার কথা ভাবার আগেই অ্যালিস একটা গভীর কুয়োর ভেতর পড়তে লাগল।

কুয়োটা খুব গভীর ছিল, অথবা সে খুব আস্তে পড়ছিল, কারণ নিচে পড়তে পড়তে চারদিকে তাকিয়ে দেখার অনেক সময় পেল। প্রথমে নিচে তাকিয়ে দেখার চেষ্টা করল, কিন্তু সেখানে খুব অন্ধকার; তারপর দেয়ালের দিকে তাকিয়ে দেখল আলমারি আর বইয়ের তাক সাজানো, আর জায়গায় জায়গায় মানচিত্র ও ছবি ঝুলছে।

যেতে যেতে তাক থেকে সে একটা বয়াম নিল, গায়ে লেখা "কমলার মোরব্বা", কিন্তু দুঃখের বিষয় সেটি খালি। নিচে কারও গায়ে লাগার ভয়ে বয়ামটা না ফেলে পড়তে পড়তেই আরেকটা আলমারিতে রেখে দিল।

"বাহ!" অ্যালিস ভাবল, "এমন পতনের পর সিঁড়ি থেকে গড়িয়ে পড়লেও আমার আর কিছু মনে হবে না! বাড়িতে সবাই ভাববে আমি কত সাহসী!"

## অধ্যায় ২. চোখের জলের পুকুর

"আরও অদ্ভুত, আরও অদ্ভুত!" অবাক হয়ে চেঁচিয়ে উঠল অ্যালিস। "আমি তো এখন পৃথিবীর সবচেয়ে বড় দূরবিনের মতো লম্বা হয়ে যাচ্ছি! বিদায়, পা!"

"আহা, আমার ছোট্ট পা দুটো, এখন তোমাদের জুতো-মোজা কে পরিয়ে দেবে? আমি তো অনেক দূরে চলে যাচ্ছি।"

## অধ্যায় ৩. এক অদ্ভুত দৌড় ও লম্বা গল্প

পাড়ে সত্যিই এক অদ্ভুত দল জমে উঠেছিল: ভিজে পালকের পাখি আর স্যাঁতসেঁতে লোমের পশুরা, সবাই ভিজে একাকার আর বিরক্ত।

প্রথম প্রশ্ন ছিল কীভাবে আবার শুকানো যায়; কিছুক্ষণের মধ্যেই অ্যালিস তাদের সঙ্গে এমনভাবে কথা বলতে লাগল যেন সারা জীবন তাদের চেনে।
'@
    }
    ur = @{
        File = "ایلس عجائبات میں"
        Text = @'
# ایلس کے عجائب گھر میں مہمات

_از لوئس کیرول_

## باب 1۔ خرگوش کے بل میں

ایلس دریا کے کنارے اپنی بہن کے پاس بیٹھے بیٹھے اور کچھ نہ کرنے سے بہت اکتا گئی تھی۔ ایک دو بار اس نے اپنی بہن کی کتاب میں جھانکا، مگر اس میں نہ تصویریں تھیں اور نہ گفتگو۔ ایلس نے سوچا، "تصویروں اور گفتگو کے بغیر کتاب کا بھلا کیا فائدہ؟"

وہ گرمی کی وجہ سے نیم غنودگی میں سوچ رہی تھی کہ کیا گل داؤدی کا ہار بنانے کے لیے اٹھنا مناسب ہوگا، کہ اچانک گلابی آنکھوں والا ایک سفید خرگوش اس کے پاس سے بھاگتا ہوا گزرا۔

اس میں کوئی خاص انوکھی بات نہ تھی، نہ ہی ایلس کو خرگوش کا یہ کہنا عجیب لگا کہ "ہائے، میں دیر کر دوں گا!" مگر جب خرگوش نے واقعی اپنے کوٹ کی جیب سے گھڑی نکال کر دیکھی اور تیزی سے آگے بڑھا، تو ایلس فوراً اٹھ کھڑی ہوئی۔ اس نے پہلے کبھی جیب یا گھڑی والا خرگوش نہیں دیکھا تھا۔ تجسس سے بھری وہ کھیت پار کر کے اس کے پیچھے دوڑی اور اسے جھاڑی کے نیچے ایک بڑے بل میں گھستے دیکھ لیا۔

اگلے ہی لمحے ایلس بھی اس کے پیچھے اتر گئی، یہ سوچے بغیر کہ باہر کیسے نکلے گی۔

بل کچھ دور تک سرنگ کی طرح سیدھا گیا اور پھر اچانک نیچے جھک گیا - اتنی تیزی سے کہ ایلس کو رکنے کا خیال بھی نہ آیا اور وہ ایک بہت گہرے کنویں میں گرنے لگی۔

یا تو کنواں بہت گہرا تھا یا وہ بہت آہستہ گر رہی تھی، کیونکہ اسے اردگرد دیکھنے اور سوچنے کا خوب وقت ملا۔ پہلے نیچے دیکھنے کی کوشش کی، مگر وہاں سخت اندھیرا تھا؛ پھر دیواروں پر نظر ڈالی تو وہاں الماریاں اور کتابوں کے خانے بنے ہوئے تھے اور جگہ جگہ نقشے اور تصویریں لگی تھیں۔

گزرتے ہوئے اس نے ایک شیشی اتاری جس پر "سنگترے کا مربہ" لکھا تھا، مگر مایوسی ہوئی کہ وہ خالی تھی۔ نیچے کسی کو چوٹ نہ لگے، اس لیے اسے گرانے کے بجائے ایک الماری میں رکھ دیا۔

ایلس نے سوچا، "ایسے گرنے کے بعد سیڑھیوں سے پھسلنا تو کوئی بڑی بات نہ لگے گی! گھر والے مجھے کتنا بہادر سمجھیں گے!"

## باب 2۔ آنسوؤں کا تالاب

ایلس نے حیرت سے پکارا، "عجیب سے عجیب تر! میں تو دنیا کی سب سے بڑی دوربین کی طرح لمبی ہوتی جا رہی ہوں! الوداع، پاؤں!"

"ہائے میرے ننھے پاؤں، اب تمہیں جوتے موزے کون پہنائے گا؟ میں تو بہت دور چلی جاؤں گی۔"

## باب 3۔ ایک انوکھی دوڑ اور لمبی کہانی

کنارے پر واقعی ایک عجیب سی محفل جمع تھی: بھیگے پروں والے پرندے اور چپکی ہوئی کھال والے جانور، سب شرابور اور ناخوش تھے۔

پہلا سوال یہی تھا کہ خشک کیسے ہوا جائے؛ چند ہی منٹوں میں ایلس ان سے ایسے گفتگو کر رہی تھی جیسے برسوں سے واقف ہو۔
'@
    }
    zh = @{
        File = "爱丽丝梦游仙境"
        Text = @'
# 爱丽丝漫游奇境记

_刘易斯·卡罗尔_

## 第一章 掉进兔子洞

爱丽丝坐在河岸边的姐姐身旁，无事可做，开始觉得非常厌倦。她曾一两次偷看姐姐正在读的书，但书里既没有插图也没有对话。“没有插图也没有对话的书，”爱丽丝心想，“有什么用呢？”

于是她迷迷糊糊地琢磨着（因为天气很热，她困得厉害），要不要起身摘些雏菊编个花环，就在这时，一只长着粉红色眼睛的白兔从她身边飞快地跑了过去。

这本身并没有什么了不起的；爱丽丝听见白兔自言自语地说“哎呀！哎呀！我要迟到了！”也没觉得太奇怪。可是当白兔真的从背心口袋里掏出一块怀表，看了一眼又匆忙赶路时，爱丽丝猛地跳了起来。她突然意识到自己从未见过穿着背心、还带着怀表的兔子。好奇心驱使着她穿过草地紧追上去，正好看见它钻进了树篱下一个大大的兔子洞。

下一秒，爱丽丝也跟着跳了下去，完全没有想过自己以后该怎么出来。

兔子洞起初像隧道一样笔直往前延伸，随后突然垂直向下，急得爱丽丝连停下来的念头都没来得及动，就已经掉进了一口非常深的井里。

要么是这口井实在太深，要么是她落得实在太慢，反正她在下坠途中有很多时间四下张望，琢磨接下来会发生什么。她先试着往下看，可是下面太黑，什么也看不清；接着她打量起井壁，发现四周装满了橱柜和书架，到处还挂着地图和画。

经过一个书架时，她顺手取下一个罐子，标签上写着“橙子果酱”，可惜里面是空的，令她十分失望。她怕掉下去砸到别人，便设法在下坠时把罐子放进了旁边的橱柜里。

“好吧！”爱丽丝心想，“经历过这样的坠落，以后就算从楼梯上摔下来我也不怕啦！家里人一定会觉得我很勇敢！”

## 第二章 眼泪池

“越来越奇怪了！”爱丽丝惊讶地叫道，一时竟忘了平日里规矩的说话方式。“我现在像世界上最大的望远镜一样越拉越长！再见了，我的脚！”

“哦，我可怜的小脚丫，以后谁来给你们穿鞋穿袜呢？我离得那么远，肯定顾不上你们啦。”

## 第三章 疯狂赛跑和长长的故事

聚集在岸边的确实是一群古怪的家伙：羽毛凌乱的鸟儿，毛发紧贴身体的兽类，个个湿透了，既狼狈又烦躁。

首先当然要讨论怎么才能把身子弄干；没过几分钟，爱丽丝就觉得和它们熟络地交谈十分自然，仿佛彼此认识了一辈子。
'@
    }
}

Remove-FileDoItem -Path $WorkDir -Permanent -IgnoreErrors
New-FileDoDirectory -Path $WorkDir

function ConvertTo-FileUrl([string]$p) { return ([System.Uri]::new($p)).AbsoluteUri }

# Assert-ChromeDirection guards the invariant the whole 13-language feature rests on: the page
# chrome carries the interface language and mirrors for RTL, while the document itself keeps its
# own language and direction. A mirrored document body would silently break Chrome's page
# translation offer - the product's entire free workflow - so a wrong frame must fail the run
# rather than reach a store listing.
function Assert-ChromeDirection([string]$htmlPath, [string]$lang, [bool]$expectRtl, [string]$chromeClass) {
    $html = Get-Content -LiteralPath $htmlPath -Raw -Encoding utf8
    if ($html -match '<html[^>]*\sdir="rtl"') {
        throw "SCREENSHOT-RTL: the document root is mirrored in $htmlPath - only the chrome may mirror"
    }
    $chrome = [regex]::Match($html, '<div class="[^"]*\b' + [regex]::Escape($chromeClass) + '\b[^"]*"[^>]*>')
    if (-not $chrome.Success) { throw "SCREENSHOT-RTL: $chromeClass missing in $htmlPath" }
    if ($chrome.Value -notmatch ('lang="' + [regex]::Escape($lang) + '"')) {
        throw "SCREENSHOT-RTL: chrome in $htmlPath does not carry lang=""$lang"" ($($chrome.Value))"
    }
    $chromeRtl = $chrome.Value -match 'dir="rtl"'
    if ($chromeRtl -ne $expectRtl) {
        throw "SCREENSHOT-RTL: chrome dir=rtl is $chromeRtl but $lang expects $expectRtl in $htmlPath"
    }
}

Add-Type -AssemblyName System.Drawing
# A throwaway --user-data-dir forces a fresh, isolated browser process so the
# headless screenshot is never handed off to an already-running Edge instance.
$EdgeProfile = Join-Path $WorkDir "edge-profile"
$Utf8NoBom = [System.Text.UTF8Encoding]::new($false)

foreach ($lang in $Language) {
    $locale = $StoreLocale[$lang]
    if (-not $locale) { throw "unknown language '$lang' - expected one of $($StoreLocale.Keys -join ' ')" }
    $sample = $Samples[$lang]
    if (-not $sample) { throw "missing localized sample for '$lang'" }
    $langDir = Join-Path $WorkDir $lang
    New-FileDoDirectory -Path $langDir
    $srcMd = Join-Path $langDir ($sample.File + ".md")
    [System.IO.File]::WriteAllText($srcMd, $sample.Text, $Utf8NoBom)

    Write-Host "Converting sample ($lang)..." -ForegroundColor Cyan
    & $Cli -notranslate -noopen -force -multipage -ui-lang $lang "$srcMd"
    if ($LASTEXITCODE -ne 0) { throw "conversion failed for $lang" }

    $bookDir = Join-Path $langDir $sample.File
    # page_002 is Chapter I (text-rich reading view); index.html is the TOC.
    $shots = @(
        @{ page = "page_002.html"; out = "reading-view-$locale.png";      chrome = "dht-navbar" },
        @{ page = "index.html";    out = "table-of-contents-$locale.png"; chrome = "dht-toolbar" }
    )
    $expectRtl = $RtlLanguages -contains $lang
    foreach ($s in $shots) {
        $pagePath = Join-Path $bookDir $s.page
        Assert-ChromeDirection $pagePath $lang $expectRtl $s.chrome
        $outPath = Join-Path $OutDir $s.out
        Remove-FileDoItem -Path $outPath -Permanent -IgnoreErrors
        & $Edge --headless=new --disable-gpu --no-first-run --hide-scrollbars `
            --user-data-dir="$EdgeProfile" --force-device-scale-factor=1 `
            --window-size=1366,768 "--screenshot=$outPath" (ConvertTo-FileUrl $pagePath) 2>$null | Out-Null
        [void](Wait-FileDoPath -Path $outPath -Condition exists -Timeout '5s')
        if (-not (Test-Path $outPath)) { throw "Edge did not produce $($s.out)" }
        $img = [System.Drawing.Image]::FromFile($outPath)
        Write-Host ("  {0,-34} {1}x{2}" -f $s.out, $img.Width, $img.Height) -ForegroundColor Green
        $img.Dispose()
    }
}
Write-Host "Screenshots written to $OutDir" -ForegroundColor Cyan
