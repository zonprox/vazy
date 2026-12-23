package api

import "strings"

// ReactionIcon represents one of the Personal Zalo reaction icons aligned with zca-js Reaction.ts
// (plus ReactionNone for removal).
type ReactionIcon string

const (
	ReactionHeart       ReactionIcon = "/-heart"
	ReactionLike        ReactionIcon = "/-strong"
	ReactionHaha        ReactionIcon = ":>"
	ReactionWow         ReactionIcon = ":o"
	ReactionCry         ReactionIcon = ":-(("
	ReactionAngry       ReactionIcon = ":-h"
	ReactionKiss        ReactionIcon = ":-*"
	ReactionTears       ReactionIcon = ":')"
	ReactionShit        ReactionIcon = "/-shit"
	ReactionRose        ReactionIcon = "/-rose"
	ReactionBrokenHeart ReactionIcon = "/-break"
	ReactionDislike     ReactionIcon = "/-weak"
	ReactionLove        ReactionIcon = ";xx"
	ReactionConfused    ReactionIcon = ";-/"
	ReactionWink        ReactionIcon = ";-)"
	ReactionFade        ReactionIcon = "/-fade"
	ReactionSun         ReactionIcon = "/-li"
	ReactionBirthday    ReactionIcon = "/-bd"
	ReactionBomb        ReactionIcon = "/-bome"
	ReactionOK          ReactionIcon = "/-ok"
	ReactionPeace       ReactionIcon = "/-v"
	ReactionThanks      ReactionIcon = "/-thanks"
	ReactionPunch       ReactionIcon = "/-punch"
	ReactionShare       ReactionIcon = "/-share"
	ReactionPray        ReactionIcon = "_()_"
	ReactionNo          ReactionIcon = "/-no"
	ReactionBad         ReactionIcon = "/-bad"
	ReactionLoveYou     ReactionIcon = "/-loveu"
	ReactionSad         ReactionIcon = "--b"
	ReactionVerySad     ReactionIcon = ":(("
	ReactionCool        ReactionIcon = "x-)"
	ReactionNerd        ReactionIcon = "8-)"
	ReactionBigSmile    ReactionIcon = ";-d"
	ReactionSunglasses  ReactionIcon = "b-)"
	ReactionNeutral     ReactionIcon = ":--|"
	ReactionSadFace     ReactionIcon = "p-("
	ReactionBye         ReactionIcon = ":-bye"
	ReactionSleepy      ReactionIcon = "|-)"
	ReactionWipe        ReactionIcon = ":wipe"
	ReactionDig         ReactionIcon = ":-dig"
	ReactionAnguish     ReactionIcon = "&-("
	ReactionHandclap    ReactionIcon = ":handclap"
	ReactionAngryFace   ReactionIcon = ">-|"
	ReactionFChair      ReactionIcon = ":-f"
	ReactionLChair      ReactionIcon = ":-l"
	ReactionRChair      ReactionIcon = ":-r"
	ReactionSilent      ReactionIcon = ";-x"
	ReactionSurprise    ReactionIcon = ":-o"
	ReactionEmbarrassed ReactionIcon = ";-s"
	ReactionAfraid      ReactionIcon = ";-a"
	ReactionSad2        ReactionIcon = ":-<"
	ReactionBigLaugh    ReactionIcon = ":))"
	ReactionRich        ReactionIcon = "$-)"
	ReactionBeer        ReactionIcon = "/-beer"
	ReactionNone        ReactionIcon = "NONE"
)

// ReactionSpec describes the wire fields required by Zalo's reaction[0] endpoint.
type ReactionSpec struct {
	Icon   string `json:"message"`
	RType  int    `json:"rType"`
	Source int    `json:"source"`
}

// AllReactions lists all canonical Personal Zalo reaction icons (aligned with zca-js Reactions enum).
var AllReactions = []ReactionIcon{
	ReactionHeart,
	ReactionLike,
	ReactionHaha,
	ReactionWow,
	ReactionCry,
	ReactionAngry,
	ReactionKiss,
	ReactionTears,
	ReactionShit,
	ReactionRose,
	ReactionBrokenHeart,
	ReactionDislike,
	ReactionLove,
	ReactionConfused,
	ReactionWink,
	ReactionFade,
	ReactionSun,
	ReactionBirthday,
	ReactionBomb,
	ReactionOK,
	ReactionPeace,
	ReactionThanks,
	ReactionPunch,
	ReactionShare,
	ReactionPray,
	ReactionNo,
	ReactionBad,
	ReactionLoveYou,
	ReactionSad,
	ReactionVerySad,
	ReactionCool,
	ReactionNerd,
	ReactionBigSmile,
	ReactionSunglasses,
	ReactionNeutral,
	ReactionSadFace,
	ReactionBye,
	ReactionSleepy,
	ReactionWipe,
	ReactionDig,
	ReactionAnguish,
	ReactionHandclap,
	ReactionAngryFace,
	ReactionFChair,
	ReactionLChair,
	ReactionRChair,
	ReactionSilent,
	ReactionSurprise,
	ReactionEmbarrassed,
	ReactionAfraid,
	ReactionSad2,
	ReactionBigLaugh,
	ReactionRich,
	ReactionBeer,
}

// Exact Zalo wire rType table synchronized with zca-js src/apis/addReaction.ts.
var reactionTable = map[string]ReactionSpec{
	"/-heart":             {Icon: "/-heart", RType: 5, Source: 6},
	"/-strong":            {Icon: "/-strong", RType: 3, Source: 6},
	":>":                  {Icon: ":>", RType: 0, Source: 6},
	":o":                  {Icon: ":o", RType: 32, Source: 6},
	string(ReactionCry):   {Icon: string(ReactionCry), RType: 2, Source: 6},
	":-(":                 {Icon: string(ReactionCry), RType: 2, Source: 6},
	":-h":                 {Icon: ":-h", RType: 20, Source: 6},
	":-*":                 {Icon: ":-*", RType: 8, Source: 6},
	string(ReactionTears): {Icon: string(ReactionTears), RType: 7, Source: 6},
	":'(":                 {Icon: string(ReactionTears), RType: 7, Source: 6},
	"/-shit":              {Icon: "/-shit", RType: 66, Source: 6},
	"/-rose":              {Icon: "/-rose", RType: 120, Source: 6},
	"/-break":             {Icon: "/-break", RType: 65, Source: 6},
	"/-weak":              {Icon: "/-weak", RType: 4, Source: 6},
	";xx":                 {Icon: ";xx", RType: 29, Source: 6},
	";-/":                 {Icon: ";-/", RType: 51, Source: 6},
	";-)":                 {Icon: ";-)", RType: 45, Source: 6},
	"/-fade":              {Icon: "/-fade", RType: 121, Source: 6},
	"/-li":                {Icon: "/-li", RType: 67, Source: 6},
	"/-bd":                {Icon: "/-bd", RType: 126, Source: 6},
	"/-bome":              {Icon: "/-bome", RType: 127, Source: 6},
	"/-ok":                {Icon: "/-ok", RType: 68, Source: 6},
	"/-v":                 {Icon: "/-v", RType: 69, Source: 6},
	"/-thanks":            {Icon: "/-thanks", RType: 70, Source: 6},
	"/-punch":             {Icon: "/-punch", RType: 71, Source: 6},
	"/-share":             {Icon: "/-share", RType: 72, Source: 6},
	"_()_":                {Icon: "_()_", RType: 73, Source: 6},
	"/-no":                {Icon: "/-no", RType: 131, Source: 6},
	"/-bad":               {Icon: "/-bad", RType: 132, Source: 6},
	"/-loveu":             {Icon: "/-loveu", RType: 133, Source: 6},
	"--b":                 {Icon: "--b", RType: 1, Source: 6},
	":((":                 {Icon: ":((", RType: 16, Source: 6},
	"x-)":                 {Icon: "x-)", RType: 21, Source: 6},
	"8-)":                 {Icon: "8-)", RType: 22, Source: 6},
	";-d":                 {Icon: ";-d", RType: 23, Source: 6},
	"b-)":                 {Icon: "b-)", RType: 26, Source: 6},
	":--|":                {Icon: ":--|", RType: 30, Source: 6},
	"p-(":                 {Icon: "p-(", RType: 35, Source: 6},
	":-bye":               {Icon: ":-bye", RType: 36, Source: 6},
	"|-)":                 {Icon: "|-)", RType: 38, Source: 6},
	":wipe":               {Icon: ":wipe", RType: 39, Source: 6},
	":-dig":               {Icon: ":-dig", RType: 42, Source: 6},
	"&-(":                 {Icon: "&-(", RType: 44, Source: 6},
	":handclap":           {Icon: ":handclap", RType: 46, Source: 6},
	">-|":                 {Icon: ">-|", RType: 47, Source: 6},
	":-f":                 {Icon: ":-f", RType: 48, Source: 6},
	":-l":                 {Icon: ":-l", RType: 49, Source: 6},
	":-r":                 {Icon: ":-r", RType: 50, Source: 6},
	";-x":                 {Icon: ";-x", RType: 52, Source: 6},
	":-o":                 {Icon: ":-o", RType: 53, Source: 6},
	";-s":                 {Icon: ";-s", RType: 54, Source: 6},
	";-a":                 {Icon: ";-a", RType: 60, Source: 6},
	":-<":                 {Icon: ":-<", RType: 61, Source: 6},
	":))":                 {Icon: ":))", RType: 62, Source: 6},
	"$-)":                 {Icon: "$-)", RType: 63, Source: 6},
	"/-beer":              {Icon: "/-beer", RType: 99, Source: 6},
}

// LookupReaction resolves a reaction icon string (or NONE / empty to remove)
// into its exact (rIcon, rType, source) tuple for the Personal Zalo reaction wire payload.
func LookupReaction(icon string) ReactionSpec {
	trimmed := strings.TrimSpace(icon)
	if trimmed == "" || strings.EqualFold(trimmed, string(ReactionNone)) {
		return ReactionSpec{Icon: "", RType: -1, Source: 6}
	}
	if spec, ok := reactionTable[trimmed]; ok {
		return spec
	}
	return ReactionSpec{Icon: trimmed, RType: -1, Source: 6}
}
