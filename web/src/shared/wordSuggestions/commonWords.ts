/**
 * Everyday words of work chat, most used first, so suggestions are useful
 * before anything has been learned. Written for TeamUp; what a person uses
 * soon outranks it.
 */
export const COMMON_WORDS: string[] = `
the and you that for with this have are not but can will your from they just all was get our about what when there
please thanks thank know need would like time okay let more some now one out today work also good team sure how been
then here should make has done check see any help want could tomorrow call meeting update share send new send after
before working think first back next still which only other week take review sorry give yesterday morning their them
than very where who were had did does doing going because into over start might look again issue message great
change task tasks people ready same two last something project available number around free soon already move right
both each better maybe made while those these many much most way long few end list side every once being until
always never another between without within during under since through against become keep kept
I'm I'll I've don't can't it's that's we're you're let's didn't doesn't won't isn't haven't wasn't couldn't shouldn't
we'll you'll they're there's what's who's wouldn't aren't
hello hi welcome afternoon evening night weekend monday tuesday wednesday thursday friday saturday sunday
january february march april june july august september october november december
minute minutes hour hours days weeks month months year years quarter deadline schedule scheduled calendar reminder
planning plan planned priority progress status report reports document documents file files folder link screenshot
email account access permission permissions password login server database website deploy deployed deployment release
released version feature features build testing test tests tested bug bugs fix fixed fixing branch merge merged
request requests requirement requirements response customer customers client clients design designs developer
development production staging backend frontend mobile application software system service services support
integration configuration environment documentation approach approval approved approve assign assigned assignee
blocked blocker blocking pending complete completed completely continue confirm confirmed confirmation connect
connected connection contact create created creating current currently data date decide decided decision delay delayed
delete deliver delivery demo depends detail details different difficult directly discuss discussed discussion
download easily either else enough ensure especially estimate even everyone everything exactly example except expect
expected explain extra feedback figure final finalize finalized finally find fine finish finished focus follow
following forward found full further future general generate generated given happen happened happening happy hard
having hear heard high hold holiday honestly hope however idea ideas immediately important improve improved
improvement include included including information inside instead interested interesting invite invited
invoice join joined joining kindly large later latest leave left level line little live local longer looking looks
lunch main maintain manage management manager mark matter mean means meant mention mentioned minor missed missing
mistake moment morning need needed needs nice nobody normal note notes nothing notice notification notifications
noticed obviously off office offline often old online open opened option options order organization original others
otherwise outside own page part particular pass past payment perfect perhaps phone picture place point points
possible possibly post prefer prepare prepared present presentation pretty previous previously price pricing problem
problems process processing product properly provide provided public publish pull push question questions quick
quickly quite raise raised rather reach read real really reason receive received recent recently record recording
refer regarding regards related remember remind remove removed replace reply resolve resolved rest result results
return revert reviewed run running safe sales save saved screen search second section seems seen select sent separate
session set setting settings setup several shared sharing short show shows sign similar simple simply single site
small solution solve someone sometimes somewhere sound sounds special specific specifically spent sprint standup step
steps stop stopped story submit submitted suggest suggested suggestion suggestions summary supposed switch table
taken taking talk target technical tell template terms themselves thing things thinking third though thought three
ticket tickets tonight together tool tools top total touch track training tried trouble true trying turn type
understand understood unfortunately unless updated updates updating upload uploaded urgent use used useful user users
using usual usually verify verified video view visit voice wait waiting walk wanted warning watch weekly whatever
whenever whether whole why window wonderful word words worked worker worry write writing written wrong yes yet
absolutely accept accepted according across action actually add added adding additional address admin advance
afterwards agenda agree agreed alert allow allowed almost alone along although amazing amount analysis announce
announcement answer anyone anything anyway apologies appear apply appointment appreciate appropriate area arrange
arrived article ask asked asking attach attached attachment attend attendance attention automatic automatically
aware away background backup bandwidth based basic basically basis begin behind believe below beside best big bit
board book booked bottom break brief briefly bring broken budget business busy button calling calls camera cancel
cancelled candidate capacity care careful carefully carry case catch cause caused certain certainly chance changed
changes changing channel chat checked checking checklist choose clarify clear clearly click close closed code
colleague colleagues column come comes comfortable coming comment comments commit common communication company
compare comparison concern concerns condition conference conflict congratulations consider considering contain
content contract control conversation copy correct correctly cost count couple course cover critical
`
  .split(/\s+/)
  .filter((w, i, all) => w !== '' && all.indexOf(w) === i);

/** What usually follows a word, most likely first. */
export const COMMON_PAIRS: Record<string, string[]> = {
  thank: ['you'],
  thanks: ['for', 'everyone'],
  good: ['morning', 'afternoon', 'evening'],
  let: ['me', 'us'],
  "let's": ['connect', 'discuss', 'start'],
  me: ['know'],
  please: ['check', 'share', 'review'],
  can: ['you', 'we'],
  could: ['you', 'we'],
  will: ['be', 'share', 'check'],
  "i'll": ['check', 'share', 'update'],
  "i'm": ['working', 'on', 'looking'],
  looking: ['into', 'forward'],
  working: ['on'],
  look: ['into', 'at'],
  need: ['to'],
  want: ['to'],
  going: ['to'],
  have: ['to', 'a'],
  do: ['you'],
  are: ['you', 'we'],
  how: ['are', 'about'],
  what: ['about', 'is'],
  in: ['the', 'progress'],
  on: ['the', 'it'],
  by: ['tomorrow', 'today', 'end'],
  end: ['of'],
  as: ['soon', 'well'],
  soon: ['as'],
  a: ['call', 'meeting', 'minute'],
  join: ['the'],
  at: ['the'],
  for: ['the', 'your'],
  of: ['the'],
  to: ['the', 'be'],
  would: ['be', 'like'],
  sounds: ['good'],
  no: ['problem', 'worries'],
  see: ['you'],
  feel: ['free'],
  free: ['to'],
  waiting: ['for'],
  talk: ['to'],
  next: ['week', 'steps'],
  last: ['week', 'night'],
  code: ['review'],
  pull: ['request'],
};
