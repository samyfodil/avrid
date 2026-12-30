package page

import (
	"html"
	"strings"
)

// PDFViewer is the viewer's document for the PDF at u, whose saved copy
// is at blob: URL save: Chrome 143's viewer, its toolbar, its sidebar of
// thumbnails and the area its plugin draws the pages in, laid out as
// Chrome lays them out (pdf_viewer.ts's and viewer_toolbar.ts's styles),
// which its script (js/web/pdfviewer.js) runs.
func PDFViewer(u, save string) []byte {
	name := html.EscapeString(PDFName(u))
	r := strings.NewReplacer("{name}", name, "{save}", html.EscapeString(save))
	var b strings.Builder
	b.WriteString(r.Replace(pdfViewerHead))
	for _, s := range []string{"sidenavToggle", "title", "center", "end"} {
		b.WriteString(r.Replace(pdfViewerParts[s]))
	}
	b.WriteString(pdfViewerTail)
	return []byte(b.String())
}

// icon is a button of the toolbar showing a Material Symbols icon, path d
// in its 960-unit box, as Chrome's cr-icon-button draws it.
func icon(id, label, d string, disabled bool) string {
	dis := ""
	if disabled {
		dis = " disabled"
	}
	return `<button class="icon" id="` + id + `" title="` + label + `" aria-label="` + label + `"` + dis +
		`><svg viewBox="0 -960 960 960"><path d="` + d + `"/></svg></button>`
}

// tab is a tab of the sidebar, selected or not.
func tab(id, label, d string, selected bool) string {
	sel, idx := "false", "-1"
	if selected {
		sel, idx = "true", "0"
	}
	return strings.Replace(icon("tab-"+id, label, d, false), "<button", `<button role="tab" aria-selected="`+sel+`" tabindex="`+idx+`" data-panel="`+id+`"`, 1)
}

// The paths of the toolbar's icons, Material Symbols' (Apache License
// 2.0, see THIRD_PARTY.md), as Chrome's viewer has them.
const (
	iconMenu     = "M144-264v-72h672v72H144Zm0-180v-72h672v72H144Zm0-180v-72h672v72H144Z"
	iconRemove   = "M232-444v-72h496v72H232Z"
	iconAdd      = "M444-444H240v-72h204v-204h72v204h204v72H516v204h-72v-204Z"
	iconFitPage  = "M263.72-96Q234-96 213-117.15T192-168v-624q0-29.7 21.16-50.85Q234.32-864 264.04-864h432.24Q726-864 747-842.85T768-792v624q0 29.7-21.16 50.85Q725.68-96 695.96-96H263.72ZM696-168v-624H264v624h432Zm0-624H264h432ZM360-600h240L480-720 360-600Zm120 360 120-120H360l120 120Z"
	iconFitWidth = "M168-192q-29.7 0-50.85-21.16Q96-234.32 96-264.04v-432.24Q96-726 117.15-747T168-768h624q29.7 0 50.85 21.16Q864-725.68 864-695.96v432.24Q864-234 842.85-213T792-192H168Zm624-504H168v432h624v-432Zm-624 0v432-432Zm192 336v-240L240-480l120 120Zm360-120L600-600v240l120-120Z"
	iconRotate   = "M528-84q-52 0-98.5-14.5T343-140l52-52q29 17 63 26.5t70 9.5q109 0 186.5-77.5T792-420q0-109-77.5-187.5T522-684l57 57-51 51-144-144 144-144 51 51-57 57q144-3 243 96.5T864-420q0 70-26.5 131t-72 106.5Q720-137 659-110.5T528-84Zm-240-96L48-420l240-240 240 240-240 240Zm0-102 138-138-138-138-138 138 138 138Zm0-138Z"
	iconAnnotate = "M547-144q-46 0-77-32t-31-80q0-69 62.5-127.5T649-454q-7-48-26-73t-49-25q-35 0-74.5 33.5T418-420q-44 68-85 100t-83 32q-45 0-72.5-31.5T150-402q0-42 20-90.5T231-599q29-41 43.5-70.5T289-719q0-11-4.5-17.5T272-743q-11 0-29 13.5T195-686l-51-50q44-44 73-62t56-18q37 0 62 27t25 68q0 33-19 75.5T287-555q-32 44-49 81.5T221-406q0 20 9 33t23 13q12 0 23.5-6.5T304-390q11-11 23.5-27.5T354-455q57-85 112-127t109-42q60 0 100 46t46 122h95v72h-92q0 95-53.5 167.5T547-144Zm3-71q37 0 69.5-53T652-381q-53 9-97.5 47.5T510-258q0 18 11.5 30.5T550-215Z"
	iconUndo     = "M288-192v-72h288q50 0 85-35t35-85q0-50-35-85t-85-35H330l93 93-51 51-180-180 180-180 51 51-93 93h246q80 0 136 56t56 136q0 80-56 136t-136 56H288Z"
	iconRedo     = "M384-192q-80 0-136-56t-56-136q0-80 56-136t136-56h246l-93-93 51-51 180 180-180 180-51-51 93-93H384q-50 0-85 35t-35 85q0 50 35 85t85 35h288v72H384Z"
	iconDownload = "M480-336 288-528l51-51 105 105v-342h72v342l105-105 51 51-192 192ZM263.72-192Q234-192 213-213.15T192-264v-72h72v72h432v-72h72v72q0 29.7-21.16 50.85Q725.68-192 695.96-192H263.72Z"
	iconPrint    = "M648-624v-120H312v120h-72v-192h480v192h-72Zm-480 72h625-625Zm539.79 96q15.21 0 25.71-10.29t10.5-25.5q0-15.21-10.29-25.71t-25.5-10.5q-15.21 0-25.71 10.29t-10.5 25.5q0 15.21 10.29 25.71t25.5 10.5ZM648-216v-144H312v144h336Zm72 72H240v-144H96v-240q0-40 28-68t68-28h576q40 0 68 28t28 68v240H720v144Zm73-216v-153.67Q793-530 781-541t-28-11H206q-16.15 0-27.07 11.04Q168-529.92 168-513.6V-360h72v-72h480v72h73Z"
	// The sidebar's, viewer-pdf-sidenav's tabs and viewer-bookmark's
	// chevron (cr:chevron-right, in a 24-unit box).
	iconThumbnails = "M216-144q-29.7 0-50.85-21.5Q144-187 144-216v-528q0-29 21.15-50.5T216-816h528q29.7 0 50.85 21.5Q816-773 816-744v528q0 29-21.15 50.5T744-144H216Zm0-72h528v-528H216v528Zm48-72h432L552-480 444-336l-72-96-108 144Zm-48 72v-528 528Z"
	iconOutline    = "M323.79-288q15.21 0 25.71-10.29t10.5-25.5q0-15.21-10.29-25.71t-25.5-10.5q-15.21 0-25.71 10.29t-10.5 25.5q0 15.21 10.29 25.71t25.5 10.5Zm0-156q15.21 0 25.71-10.29t10.5-25.5q0-15.21-10.29-25.71t-25.5-10.5q-15.21 0-25.71 10.29t-10.5 25.5q0 15.21 10.29 25.71t25.5 10.5Zm0-156q15.21 0 25.71-10.29t10.5-25.5q0-15.21-10.29-25.71t-25.5-10.5q-15.21 0-25.71 10.29t-10.5 25.5q0 15.21 10.29 25.71t25.5 10.5ZM432-288h240v-72H432v72Zm0-156h240v-72H432v72Zm0-156h240v-72H432v72ZM216-144q-29.7 0-50.85-21.15Q144-186.3 144-216v-528q0-29.7 21.15-50.85Q186.3-816 216-816h528q29.7 0 50.85 21.15Q816-773.7 816-744v528q0 29.7-21.15 50.85Q773.7-144 744-144H216Zm0-72h528v-528H216v528Zm0-528v528-528Z"
	iconChevron    = "M10 6L8.59 7.41 13.17 12l-4.58 4.59L10 18l6-6z"
	iconMore       = "M479.79-192Q450-192 429-213.21t-21-51Q408-294 429.21-315t51-21Q510-336 531-314.79t21 51Q552-234 530.79-213t-51 21Zm0-216Q450-408 429-429.21t-21-51Q408-510 429.21-531t51-21Q510-552 531-530.79t21 51Q552-450 530.79-429t-51 21Zm0-216Q450-624 429-645.21t-21-51Q408-726 429.21-747t51-21Q510-768 531-746.79t21 51Q552-666 530.79-645t-51 21Z"
	// The find bar's, avrid's own.
	iconUp    = "M480-528 296-344l-56-56 240-240 240 240-56 56-184-184Z"
	iconDown  = "M480-344 240-584l56-56 184 184 184-184 56 56-240 240Z"
	iconClose = "m256-200-56-56 224-224-224-224 56-56 224 224 224-224 56 56-224 224 224 224-56 56-224-224-224 224Z"
)

const pdfViewerHead = `<!DOCTYPE html><html dir="ltr" lang="en"><head><meta charset="utf-8"><title>{name}</title><style>
html, body { height: 100%; margin: 0; }
body { background-color: rgb(40, 40, 40); font-family: Roboto, "Noto Sans", Arial, sans-serif; font-size: 13px; line-height: 20.02px;
  overflow: hidden; user-select: none; }
#viewer { display: flex; flex-direction: column; height: 100%; width: 100%; }
#toolbar { align-items: center; background-color: rgb(60, 60, 60); color: white; display: flex; flex: none; height: 56px; padding: 0 16px;
  position: relative; z-index: 1; }
#start, #end { flex: 1; }
#start { align-items: center; display: flex; overflow: hidden; padding-inline-end: 20px; }
#title { font-size: 0.87rem; font-weight: 500; margin-inline-start: 16px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#center { align-items: center; display: flex; }
#end { display: flex; justify-content: flex-end; padding-inline-start: 20px; text-align: end; white-space: nowrap; }
.sep { background: rgba(255, 255, 255, 0.3); flex: none; height: 20px; width: 1px; }
#pageselector { align-items: center; color: #fff; direction: ltr; display: inline-flex; font-size: 0.81rem; height: 36px;
  margin-inline-end: 20px; text-align: center; --digits: 1; }
input { background: rgba(0, 0, 0, 0.5); border: none; border-radius: 0; caret-color: currentColor; color: inherit; font-family: inherit;
  font-size: 13.3333px; line-height: inherit; margin: 0 4px; max-height: 56px; outline: none; padding: 0 4px; text-align: center; width: 5ch; }
#pageselector input { color: white; margin: 0; width: calc(max(2, var(--digits)) * 1ch + 1px); }
#pagelength { width: calc(max(2, var(--digits)) * 1ch + 1px); }
#divider { margin: 0 4px; }
#zoom-controls { align-items: center; display: flex; padding: 0 4px; }
button.icon { align-items: center; appearance: none; background: none; border: 0; border-radius: 50%; color: rgb(241, 241, 241); cursor: pointer;
  display: inline-flex; fill: rgb(241, 241, 241); flex: none; height: 32px; justify-content: center; margin: 0; outline: none; padding: 0; width: 32px; }
button.icon:hover { background: rgba(255, 255, 255, 0.08); }
button.icon[disabled] { cursor: auto; opacity: 0.38; pointer-events: none; }
button.icon svg { display: block; height: 20px; width: 20px; }
#fit { margin-inline-start: 12px; }
#annotate-controls { align-items: center; display: flex; margin-inline-start: 6px; }
#annotate-controls .sep { margin-inline: 6px; }
#save, #print, #more { margin-inline-start: 4px; }
@media (max-width: 600px) { #title, #zoom-controls input { display: none; } }
@media (max-width: 500px) { #start, #fit { display: none; } }
@media (max-width: 420px) { #center { display: none; } #end { padding-inline-start: initial; text-align: center; } }
@media (max-width: 200px), (max-height: 250px) { #toolbar { display: none; } }
#container { display: flex; flex: 1; overflow: hidden; position: relative; }
#sidenav-container { border-inline-end: 1px solid rgb(94, 94, 94); flex: none; overflow: hidden; width: 300px;
  transition: transform 250ms cubic-bezier(0.6, 0, 0, 1); }
#sidenav-container.closed { transform: translateX(-100%); transition: transform 200ms cubic-bezier(0.6, 0, 0, 1), visibility 200ms, width 0ms 200ms;
  visibility: hidden; width: 0; }
#sidenav-container.floating { bottom: 0; position: absolute; top: 56px; z-index: 1; }
@media (max-width: 500px), (max-height: 250px) { #sidenav-container, #sidenavToggle { display: none; } }
#sidenav { background-color: rgb(40, 41, 42); color: white; display: flex; height: 100%; width: 300px; }
#icons { display: flex; flex-direction: column; flex: none; position: relative; width: 64px; }
#icons[hidden] { display: none; }
.tab-wrap { height: 36px; margin: 12px 0; position: relative; }
.tab-wrap button.icon { margin: 2px 0 0 18px; }
.tab-wrap button.icon[aria-selected="true"] { fill: rgb(138, 180, 248); }
#tab-indicator { background: rgb(138, 180, 248); border-radius: 0 3px 3px 0; height: 36px; left: 0; position: absolute; top: 12px;
  transition: transform 250ms cubic-bezier(0.4, 0, 0.2, 1); width: 4px; }
#content { flex: 1; min-width: 0; }
#icons:not([hidden]) + #content #thumbnails { padding-inline-end: 28px; }
#thumbnails { box-sizing: border-box; height: 100%; overflow: auto; padding-bottom: 24px; scrollbar-width: none; text-align: center; width: 100%; }
#outline { box-sizing: border-box; height: 100%; overflow: auto; padding-inline-end: 20px; padding-top: 20px; scrollbar-width: none; }
#thumbnails[hidden], #outline[hidden] { display: none; }
.bm-item { align-items: flex-start; cursor: pointer; display: flex; padding: 5px 0; transition: background-color 100ms ease-out; }
.bm-item:hover { background-color: rgb(95, 99, 104); }
.bm-item:active { background-color: rgba(255, 255, 255, 0.25); }
.bm-expand { align-items: center; background: none; border: 0; border-radius: 50%; color: white; cursor: pointer; display: flex; fill: white;
  flex: none; height: 28px; justify-content: center; margin: -4px 0; padding: 0; width: 28px; }
.bm-expand svg { height: 16px; transition: transform 150ms; width: 16px; }
.bm-expand[aria-expanded="true"] svg { transform: rotate(90deg); }
.bm-leaf .bm-expand { visibility: hidden; }
.bm-title { line-height: 20.02px; min-width: 0; overflow-wrap: anywhere; }
.bm-kids[hidden] { display: none; }
.thumb { display: block; padding-top: 24px; }
.frame { align-items: center; background-color: white; cursor: pointer; display: flex; height: 140px; justify-content: center; margin: 0 auto 12px; width: 108px; }
.thumb.active .frame { box-shadow: 0 0 0 6px rgb(138, 180, 248); }
.frame canvas { display: block; opacity: 0.5; }
.thumb.active canvas { opacity: 1; }
.frame:hover canvas { opacity: 0.7; }
.pn { line-height: 1; }
#main { flex: 1; overflow: hidden; position: relative; }
#plugin { display: block; height: 100%; width: 100%; }
#find { align-items: center; background: rgb(41, 42, 45); border-radius: 0 0 8px 8px; box-shadow: rgba(0, 0, 0, 0.3) 0 1px 2px, rgba(0, 0, 0, 0.15) 0 2px 6px 2px;
  color: rgb(232, 234, 237); display: none; gap: 4px; padding: 6px 8px; position: absolute; right: 16px; top: 0; }
#find.open { display: flex; }
#find input { background: transparent; margin: 0; text-align: start; width: 180px; }
#findCount { color: rgb(154, 160, 166); min-width: 40px; text-align: end; }
#menu { background-color: rgb(32, 33, 36); border-radius: 4px; box-shadow: rgba(0, 0, 0, 0.3) 0 1px 2px, rgba(0, 0, 0, 0.15) 0 3px 6px 2px;
  min-width: 128px; padding: 8px 0; position: absolute; z-index: 3; }
#menu[hidden], #props-backdrop[hidden], #dlmenu[hidden] { display: none; }
#dlmenu { background-color: rgb(32, 33, 36); border-radius: 4px; box-shadow: rgba(0, 0, 0, 0.3) 0 1px 2px, rgba(0, 0, 0, 0.15) 0 3px 6px 2px;
  padding: 8px 0; position: absolute; z-index: 3; }
#dlmenu .dropdown-item { font-size: 13px; min-height: 36px; padding: 8px 24px; }
#plugin { outline: none; }
.dropdown-item { align-items: center; background: none; border: 0; box-sizing: border-box; color: rgb(232, 234, 237); cursor: pointer; display: flex;
  font: inherit; min-height: 32px; outline: none; padding: 8px 16px 8px 12px; text-align: start; white-space: nowrap; width: 100%; }
.dropdown-item:hover, .dropdown-item:focus { background-color: rgb(95, 99, 104); }
.dropdown-item:disabled { cursor: default; opacity: 0.38; background: none; }
.check-container { display: inline-flex; margin-inline-end: 12px; width: 16px; }
.check-container svg { fill: currentColor; height: 20px; width: 20px; }
.dropdown-item[aria-checked="false"] svg { display: none; }
#menu hr { border: 0; border-top: 1px solid rgba(255, 255, 255, 0.1); margin: 6.5px 0; }
#props-backdrop { align-items: center; background-color: rgba(0, 0, 0, 0.6); display: flex; inset: 0; justify-content: center; position: absolute; z-index: 4; }
#props { background-color: rgb(40, 41, 44); border-radius: 8px; box-shadow: rgba(0, 0, 0, 0.12) 0 0 16px, rgba(0, 0, 0, 0.24) 0 16px 16px;
  color: rgb(227, 227, 227); width: fit-content; }
#props h2 { font-size: 15px; font-weight: 400; line-height: 15px; margin: 0; outline: none; padding: 20px 20px 16px; }
#props table { border-collapse: collapse; margin: 0 20px; }
#props td { line-height: 20px; padding: 1px 0; vertical-align: top; }
#props td.name { padding-inline-end: 12px; white-space: nowrap; }
#props td.value { color: rgb(196, 199, 197); max-width: 300px; min-width: 200px; padding: 1px; width: 200px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#props td.value.wrap { white-space: normal; }
#props tr.break { border-bottom: 1px solid rgb(218, 220, 224); }
#props tr.break td { padding-bottom: 8px; }
#props tr.break + tr td { padding-top: 8px; }
#props .buttons { display: flex; justify-content: flex-end; padding: 16px; }
#main:fullscreen { background-color: rgb(40, 40, 40); }
#viewer.locked #center, #viewer.locked #end { visibility: hidden; }
#pw-backdrop { align-items: center; background-color: rgba(0, 0, 0, 0.6); display: flex; inset: 0; justify-content: center; position: absolute; z-index: 4; }
#annotate.active { background-color: rgba(255, 255, 255, 0.24); fill: rgb(168, 199, 250); }
.ink button.icon { fill: rgb(199, 199, 199); }
.ink button.icon[aria-checked="true"], .ink button.icon[aria-expanded="true"] { background-color: rgba(76, 141, 246, 0.32); fill: rgb(168, 199, 250); }
.ink[hidden], .ink .dd-menu[hidden] { display: none; }
.ink .brushes, .ink .sizes { display: flex; justify-content: center; }
.ink .colors { display: grid; grid-template-columns: repeat(5, 48px); justify-content: center; }
.ink .color-item { align-items: center; display: flex; height: 48px; justify-content: center; width: 48px; }
.ink .color-chip { appearance: none; background: var(--item-color); border: 1px solid rgb(143, 143, 143); border-radius: 50%; box-sizing: border-box;
  cursor: pointer; height: 24px; margin: 0; padding: 0; width: 24px; }
.ink .color-chip[aria-checked="true"] { height: 36px; width: 36px; }
.ink .sizes button.icon { height: 36px; margin: 6px; width: 36px; }
.ink .sizes button.icon svg { height: 24px; width: 24px; }
#inkbar { align-items: center; background-color: rgb(40, 41, 42); border-radius: 24px 24px 0 0; bottom: 0; display: flex; left: 50%;
  padding: 12px; position: absolute; transform: translateX(-50%); z-index: 1; }
#inkbar .brushes { gap: 8px; padding: 2px 4px 2px 2px; }
#inkbar .vsep { background: rgba(255, 255, 255, 0.3); height: 20px; margin-inline: 10px; width: 1px; }
#inkbar .dd { display: flex; padding: 2px 4px; position: relative; }
#inkbar .dd:last-child { padding-inline-end: 2px; }
#inkbar .dd > button.icon { border-radius: 100px; }
#inkbar .dd .chip { border: 1px solid rgb(143, 143, 143); border-radius: 50%; box-sizing: border-box; height: 22px; width: 22px; }
#inkbar .dd-menu { background-color: rgb(40, 41, 42); border-radius: 8px; bottom: 48px; left: 50%; margin-bottom: 4px; padding: 0 8px;
  position: absolute; transform: translateX(-50%); }
#inkbar .colors { padding: 20px; }
#inkpanel { background-color: rgb(40, 41, 42); border-inline-start: 1px solid rgb(94, 94, 94); color: white; flex: none; overflow: auto; width: 288px; }
#inkpanel .brushes { border-bottom: 1px solid rgb(94, 94, 94); gap: 16px; padding: 12px 0; }
#inkpanel .brushes button.icon { height: 48px; width: 48px; }
#inkpanel .options { padding: 27px 24px 24px; }
#inkpanel h2 { font-size: 13px; font-weight: 400; line-height: 20px; margin: 0; margin-inline-start: 6px; }
#inkpanel .sizes, #inkpanel .colors { margin: 16px 0 32px; }
#pw-backdrop[hidden] { display: none; }
#pw { background-color: rgb(41, 42, 45); border-radius: 8px; box-shadow: rgba(0, 0, 0, 0.12) 0 0 16px, rgba(0, 0, 0, 0.24) 0 16px 16px;
  color: rgb(227, 227, 227); width: 512px; }
#pw .title { font-size: 15px; line-height: 15px; padding: 20px 20px 16px; }
#pw .body { padding: 0 20px 19px; }
#pw.invalid .body { padding-bottom: 6.5px; }
#pw-message { color: rgb(196, 199, 197); line-height: 20px; }
#pw-field { background-color: rgb(68, 71, 70); border-radius: 8px 8px 0 0; height: 36px; margin-top: 16px; position: relative; }
#pw-field::after { border-bottom: 1px solid rgb(142, 145, 143); bottom: 0; content: ""; left: 0; position: absolute; right: 0; }
#pw-input { background: transparent; border: 0; color: rgb(227, 227, 227); font: inherit; font-size: 12px; height: 16px; left: 10px; line-height: 16px;
  margin: 0; outline: none; padding: 0; position: absolute; text-align: start; top: 10px; width: 452px; }
#pw-underline { background-color: rgb(168, 199, 250); bottom: 0; height: 2px; left: 0; position: absolute; right: 0; visibility: hidden; z-index: 1; }
#pw-field:focus-within #pw-underline { visibility: visible; }
#pw.invalid #pw-underline { background-color: rgb(242, 184, 181); visibility: visible; }
#pw-error { color: rgb(242, 184, 181); display: none; font-size: 11px; line-height: 16px; margin-top: 1.5px; padding-inline-start: 10px; }
#pw.invalid #pw-error { display: block; }
#pw .buttons { display: flex; justify-content: flex-end; padding: 16px; }
#pw-submit, #props-close { background-color: rgb(168, 199, 250); border: 0; border-radius: 100px; color: rgb(6, 46, 111); cursor: pointer; font: inherit;
  font-weight: 500; height: 36px; padding: 0 16px; }
#pw-submit:disabled { opacity: 0.38; }
</style></head><body><div id="viewer"><div id="toolbar">`

// pdfViewerParts are the toolbar's parts, then the sidebar, the
// plugin's area and the find bar; the thumbnails are the script's.
var pdfViewerParts = map[string]string{
	"sidenavToggle": `<div id="start">` + strings.Replace(icon("sidenavToggle", "Toggle sidebar", iconMenu, false), "<button", `<button aria-expanded="true"`, 1),
	"title":         `<span id="title">{name}</span></div>`,
	"center": `<div id="center"><span id="pageselector"><input id="pageSelector" aria-label="Page number" value="1"><span id="divider">/</span>` +
		`<span id="pagelength">1</span></span><span class="sep"></span><span id="zoom-controls">` +
		icon("zoomOut", "Zoom out", iconRemove, false) + `<input id="zoom" aria-label="Zoom level" value="100%">` +
		icon("zoomIn", "Zoom in", iconAdd, false) + `</span><span class="sep"></span>` +
		strings.Replace(icon("fit", "Fit to page", iconFitPage, false), "<button", `<button data-page="`+iconFitPage+`" data-width="`+iconFitWidth+`"`, 1) + icon("rotate", "Rotate counterclockwise", iconRotate, false) +
		`<span id="annotate-controls"><span class="sep"></span>` + strings.Replace(icon("annotate", "Draw", iconAnnotate, false), "<button", `<button aria-pressed="false"`, 1) +
		`<span class="sep"></span>` + icon("undo", "Undo", iconUndo, true) + icon("redo", "Redo", iconRedo, true) + `</span></div>`,
	"end": `<div id="end">` + icon("save", "Download", iconDownload, false) + icon("print", "Print", iconPrint, false) +
		icon("more", "More actions", iconMore, false) + `</div></div><div id="container"><div id="sidenav-container"><div id="sidenav">` +
		`<div id="icons" role="tablist" hidden><div id="tab-indicator"></div><div class="tab-wrap">` + tab("thumbnails", "Thumbnails", iconThumbnails, true) +
		`</div><div class="tab-wrap">` + tab("outline", "Document outline", iconOutline, false) + `</div></div>` +
		`<div id="content"><div id="thumbnails" role="tabpanel"></div><div id="outline" role="tree" hidden></div></div></div></div><div id="main"><canvas id="plugin" tabindex="0" width="0" height="0"></canvas>` +
		`<div id="inkbar" class="ink" hidden></div>` +
		`<div id="find"><input id="findInput" aria-label="Find in document"><span id="findCount"></span>` +
		icon("findPrev", "Previous", iconUp, false) + icon("findNext", "Next", iconDown, false) + icon("findClose", "Close", iconClose, false) +
		`</div></div><div id="inkpanel" class="ink" hidden></div></div><a id="saveLink" href="{save}" download="{name}" hidden></a>` +
		`<div id="menu" role="menu" hidden>` + menuItem("two-page-view-button", "Two page view", "checkbox") + menuItem("show-annotations-button", "Annotations", "checkbox") +
		`<hr>` + menuItem("present-button", "Present", "menuitem") + menuItem("properties-button", "Document properties", "menuitem") + `</div>` +
		`<div id="dlmenu" role="menu" hidden><button id="save-edited" class="dropdown-item" role="menuitem" tabindex="-1">With your changes</button>` +
		`<button id="save-original" class="dropdown-item" role="menuitem" tabindex="-1">Without your changes</button></div>` +
		`<div id="props-backdrop" hidden><div id="props" role="dialog" aria-labelledby="props-title"><h2 id="props-title" tabindex="-1">Document properties</h2>` +
		`<table><tbody id="props-rows"></tbody></table><div class="buttons"><button id="props-close">Close</button></div></div></div>` +
		`<div id="pw-backdrop" hidden><div id="pw" role="dialog" aria-labelledby="pw-title"><div id="pw-title" class="title">Password required</div>` +
		`<div class="body"><div id="pw-message">This document is password protected.  Please enter a password.</div>` +
		`<div id="pw-field"><input id="pw-input" type="password" aria-label="Password"><div id="pw-underline"></div></div>` +
		`<div id="pw-error">Incorrect password</div></div><div class="buttons"><button id="pw-submit">Submit</button></div></div></div>`,
}

// menuItem is an item of the viewer's more actions menu
// (viewer_toolbar.html.ts), a checkbox's with its check.
func menuItem(id, text, role string) string {
	check := ""
	if role == "checkbox" {
		check = ` aria-checked="false"`
	}
	return `<button id="` + id + `" class="dropdown-item" role="` + role + `"` + check + ` tabindex="-1"><span class="check-container">` +
		`<svg viewBox="0 -960 960 960"><path d="M389-267 195-460l51-52 143 143 325-324 51 51-376 375Z"/></svg></span>` + text + `</button>`
}

const pdfViewerTail = `</div></body></html>`
