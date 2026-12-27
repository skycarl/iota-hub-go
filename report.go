package iotahub

// ReportSite is where the observer stood, as the report records it (PII).
// Visible only to the observation's owner and to observation.view_pii
// holders; null for everyone else.
type ReportSite struct {
	// The observing location's name.
	ObservingLocation string `json:"observing_location"`
	// Latitude as entered, with its hemisphere, e.g. '32 13 18.1 N' (a JSON report
	// gives signed decimal degrees)
	Latitude string `json:"latitude"`
	// Longitude as entered, with its hemisphere, e.g. '110 56 41.2 W' (a JSON
	// report gives signed decimal degrees)
	Longitude string `json:"longitude"`
	// Elevation with its unit, e.g. '780 m'.
	Elevation string `json:"elevation"`
	// Geodetic datum, e.g. 'WGS84'.
	Datum string `json:"datum"`
	// JSON reports only: the station's latitude as announced in OccultWatcher
	// Cloud, signed decimal degrees.
	StationLatitude string `json:"station_latitude"`
	// JSON reports only: the station's longitude as announced in OccultWatcher
	// Cloud, signed decimal degrees.
	StationLongitude string `json:"station_longitude"`
	// JSON reports only: the station's altitude as announced in OccultWatcher
	// Cloud, with its unit, e.g. '780 m'.
	StationAltitude string `json:"station_altitude"`
}

// ReportDetails is the report's equipment, conditions and timing (not PII).
type ReportDetails struct {
	// Started Observing time; ISO 8601 time of day (UTC), e.g. '04:12:07.245000'.
	StartedObserving string `json:"started_observing"`
	// Disappearance time as the observer entered it; ISO 8601 time of day (UTC),
	// e.g. '04:12:07.245000'. Null for a JSON report, whose times are already
	// corrected.
	DUncorrected string `json:"d_uncorrected"`
	// Disappearance time after the form's camera-delay correction; ISO 8601 time
	// of day (UTC), e.g. '04:12:07.245000'. Null when the form had no correction
	// for the camera.
	DCorrected string `json:"d_corrected"`
	// Reappearance time after camera-delay correction; ISO 8601 time of day (UTC),
	// e.g. '04:12:07.245000'.
	RCorrected string `json:"r_corrected"`
	// Reappearance time as the observer entered it; ISO 8601 time of day (UTC),
	// e.g. '04:12:07.245000'.
	RUncorrected string `json:"r_uncorrected"`
	// Disappearance error bar at 68.3 %, seconds.
	DErr68 *float64 `json:"d_err_68"`
	// Disappearance error bar at 95 %, seconds.
	DErr95 *float64 `json:"d_err_95"`
	// Disappearance error bar at 99.73 %, seconds.
	DErr9973 *float64 `json:"d_err_9973"`
	// Reappearance error bar at 68.3 %, seconds.
	RErr68 *float64 `json:"r_err_68"`
	// Reappearance error bar at 95 %, seconds.
	RErr95 *float64 `json:"r_err_95"`
	// Reappearance error bar at 99.73 %, seconds.
	RErr9973 *float64 `json:"r_err_9973"`
	// JSON reports only: the single disappearance error (±), seconds, a 1-sigma
	// (68 % confidence) half-width.
	DErr *float64 `json:"d_err"`
	// JSON reports only: the single reappearance error (±), seconds, a 1-sigma (68
	// % confidence) half-width.
	RErr *float64 `json:"r_err"`
	// Stopped Observing time; ISO 8601 time of day (UTC), e.g. '04:12:07.245000'.
	StoppedObserving string `json:"stopped_observing"`
	// Telescope aperture with its unit, e.g. '8 in'.
	Aperture string `json:"aperture"`
	// Telescope f/ratio.
	FRatio string `json:"f_ratio"`
	// Telescope type.
	TelescopeType string `json:"telescope_type"`
	// Time source.
	TimingSource string `json:"timing_source"`
	// Timing method.
	TimingMethod string `json:"timing_method"`
	// Timing device.
	TimingDevice string `json:"timing_device"`
	// Occultation timing extractor (analysis program)
	OTEUsed string `json:"ote_used"`
	// Camera model/type.
	DetectorModel string `json:"detector_model"`
	// Video format.
	VideoFormat string `json:"video_format"`
	// Exposure/integration.
	Integration string `json:"integration"`
	// Clouds / transparency.
	Clouds string `json:"clouds"`
	// Image stability.
	Stability string `json:"stability"`
	// JSON reports only: the observation comment the report carries for the
	// archive (reportData.comments), as plain text with its line breaks (LF). Not
	// the observation's own comments, which are the reviewer note.
	ArchiveComment string `json:"archive_comment"`
	// JSON reports only: the warnings the observer confirmed in the program that
	// wrote the report before submitting
	// (optionalData.analysis.acknowledgedMessages), verbatim as plain text.
	AcknowledgedMessages []string `json:"acknowledged_messages"`
	// JSON reports only: every event of the report (reportData.events), in report
	// order, the first included. Several for a double star or an asteroid's
	// satellite. Null for a spreadsheet, a miss, or a report stored before events
	// were read.
	Events []ReportEvent `json:"events"`
	// JSON reports only: reportData.observers.moreThanListed (more observers than
	// the names listed, 'et al.')
	ObserversMoreThanListed *bool `json:"observers_more_than_listed"`
	// JSON reports only: the camera model whose instrumental delays were used
	// (optionalData.equipment.cameraModelForDelays)
	CameraModelForDelays string `json:"camera_model_for_delays"`
	// JSON reports only: delays and time-base values.
	TimingDetail *ReportTimingDetail `json:"timing_detail"`
	// JSON reports only: the light curve sent.
	LightCurve *ReportLightCurve `json:"light_curve"`
	// JSON reports only: the recording's span.
	Recording *ReportRecording `json:"recording"`
	// JSON reports only: where the event was identified from.
	Prediction *ReportPrediction `json:"prediction"`
	// JSON reports only: the region and station number.
	Submission *ReportSubmission `json:"submission"`
	// JSON reports only: the report's double-star analysis
	// (optionalData.analysis.doubleStars), one entry per pair of events.
	DoubleStars []ReportDoubleStar `json:"double_stars"`
	// JSON reports only: the corrections the observer entered when reporting
	// (optionalData.analysis.timingCorrections), already in every time and error.
	TimingCorrections *ReportTimingCorrections `json:"timing_corrections"`
	// JSON reports only: the events the observer pointed out on the chart rather
	// than the program finding them, as 1-based indexes into reportData.events
	// (optionalData.analysis.userSelectedEvents)
	UserSelectedEvents []int `json:"user_selected_events"`
}

// ReportDoubleStar is one entry of a JSON report's
// optionalData.analysis.doubleStars: the two events of a double star and how
// the light splits between them.
type ReportDoubleStar struct {
	// Star A's event: a 1-based index into reportData.events.
	EventA *int `json:"event_a"`
	// Star B's event: a 1-based index into reportData.events.
	EventB *int `json:"event_b"`
	// Order of the D and R steps, as written ('ABAB')
	Arrangement string `json:"arrangement"`
	// Star A's share of the combined light (0-1)
	LightA *float64 `json:"light_a"`
	// Star B's share of the combined light (0-1)
	LightB *float64 `json:"light_b"`
	// Magnitude difference B - A.
	DeltaMagnitude *float64 `json:"delta_magnitude"`
	// Star B's share measured at D (0-1)
	LightBAtD *float64 `json:"light_b_at_d"`
	// Star B's share measured at R (0-1)
	LightBAtR *float64 `json:"light_b_at_r"`
	// Star A's drop (0-1)
	DropA *float64 `json:"drop_a"`
	// Star B's drop (0-1)
	DropB *float64 `json:"drop_b"`
	// Measured total drop (0-1)
	MeasuredDrop *float64 `json:"measured_drop"`
	// Predicted total drop (0-1)
	PredictedDrop *float64 `json:"predicted_drop"`
	// Which star is A and which is B is ambiguous.
	OrderingAmbiguous *bool `json:"ordering_ambiguous"`
	// What found the double star, as written.
	FoundBy string `json:"found_by"`
	// Edge model, as written.
	Edges string `json:"edges"`
	// The report's test of star B.
	StarB *ReportStarB `json:"star_b"`
	// The two stars' magnitudes, when the report has any.
	Hints *ReportDoubleStarHints `json:"hints"`
}

// ReportDoubleStarHints holds a double star's hints: the two stars'
// magnitudes.
type ReportDoubleStarHints struct {
	// The brighter star's event: a 1-based index into reportData.events.
	BrighterEvent *int `json:"brighter_event"`
	// The fainter star's event: a 1-based index into reportData.events.
	FainterEvent *int `json:"fainter_event"`
	// One entry per band.
	Magnitudes []ReportMagnitude `json:"magnitudes"`
}

// ReportEvent is one event (a disappearance/reappearance pair) of a JSON
// report. A double star or an asteroid's satellite gives one report several
// events; the first is also the report's top-level d_corrected / r_corrected
// / d_err / r_err.
type ReportEvent struct {
	// Disappearance time (already corrected in the report); ISO 8601 time of day
	// (UTC), e.g. '04:12:07.245000'.
	DCorrected string `json:"d_corrected"`
	// Reappearance time (already corrected in the report); ISO 8601 time of day
	// (UTC), e.g. '04:12:07.245000'.
	RCorrected string `json:"r_corrected"`
	// The disappearance error (±, 1-sigma), seconds.
	DErr *float64 `json:"d_err"`
	// The reappearance error (±, 1-sigma), seconds.
	RErr *float64 `json:"r_err"`
	// Signal-to-noise ratio.
	SNR *float64 `json:"snr"`
	// The event is of the second star of a double star.
	SecondStar bool `json:"second_star"`
}

// ReportLightCurve is a JSON report's optionalData.lightCurve: the light
// curve file sent with the report.
type ReportLightCurve struct {
	// The light curve's file name.
	File string `json:"file"`
	// Data points in it.
	Points *int `json:"points"`
	// First frame it was cut to; null when it is the whole curve.
	FramesFrom *int `json:"frames_from"`
	// Last frame it was cut to; null when it is the whole curve.
	FramesTo *int `json:"frames_to"`
	// Comparison stars measured.
	ComparisonStars *int `json:"comparison_stars"`
}

// ReportMagnitude is one band of a double star's hints.magnitudes. Here A is
// the brighter star and B the fainter one, whichever goes first.
type ReportMagnitude struct {
	// The band, as written: V, R.
	Band string `json:"band"`
	// The brighter star's magnitude from its drop.
	MagA *float64 `json:"mag_a"`
	// The fainter star's magnitude from its drop.
	MagB *float64 `json:"mag_b"`
	// mag_a's error.
	MagAError *float64 `json:"mag_a_error"`
	// mag_b's error.
	MagBError *float64 `json:"mag_b_error"`
	// The magnitude of the two stars together.
	MagTogether *float64 `json:"mag_together"`
	// The star's magnitude in the prediction.
	CatalogueMag *float64 `json:"catalogue_mag"`
}

// ReportPrediction is a JSON report's optionalData.prediction: where the
// event was identified from.
type ReportPrediction struct {
	// Where the event came from, as the report writes it:
	// OccultWatcherCloudMyEvents, OccultWatcherCloudSearch, OccultLocal, Pasted.
	Source string `json:"source"`
	// The OccultWatcher Cloud event id the report names, as written. It becomes
	// the observation's OWC link on each upload of the report, kept when OWC
	// confirms it and dropped (the Hub's own match runs instead) when OWC has no
	// such event or it is for another asteroid or star;
	// owc.resolution.report_check says which.
	OWCEventID string `json:"owc_event_id"`
}

// ReportRecording is a JSON report's optionalData.recording: when the
// recording the light curve came from starts and ends.
type ReportRecording struct {
	// Recording start, ISO 8601 UTC ('...Z')
	StartUTC string `json:"start_utc"`
	// Recording end, ISO 8601 UTC ('...Z')
	EndUTC string `json:"end_utc"`
}

// ReportStarB is the report's test of whether the second star of a double
// star is real.
type ReportStarB struct {
	// The test's p-value.
	PValue *float64 `json:"p_value"`
	// The p-value is an upper bound.
	PValueIsBound *bool `json:"p_value_is_bound"`
	// Trials run.
	Trials *int `json:"trials"`
	// The verdict, as written (e.g. 'Probable')
	Verdict string `json:"verdict"`
	// A slow (diffraction) edge fits as well.
	SlowEdgeFitsAsWell *bool `json:"slow_edge_fits_as_well"`
	// A similar step was found elsewhere.
	StepElsewhere *bool `json:"step_elsewhere"`
	// Spread of the D step, data points.
	DSpreadPoints *float64 `json:"d_spread_points"`
	// Spread of the R step, data points.
	RSpreadPoints *float64 `json:"r_spread_points"`
	// Similar D steps found elsewhere.
	DElsewhere *float64 `json:"d_elsewhere"`
	// Similar R steps found elsewhere.
	RElsewhere *float64 `json:"r_elsewhere"`
	// Why the verdict is Doubtful, in words.
	Doubtful string `json:"doubtful"`
	// p-value of a full disappearance.
	FullDisappearancePValue *float64 `json:"full_disappearance_p_value"`
	// The verdict was lifted by a full disappearance.
	LiftedByFullDisappearance *bool `json:"lifted_by_full_disappearance"`
	// AABB only: the significance of the other dip (there are no trials and no
	// p-value then)
	Z *float64 `json:"z"`
}

// ReportSubmission is a JSON report's optionalData.submission region and
// station number (the announced station position is in [ReportSite]).
type ReportSubmission struct {
	// The region reported to, as the report writes it: Australasia, Europe,
	// NorthAmerica, Other.
	Region string `json:"region"`
	// The station's number on the OccultWatcher Cloud event (1-based)
	StationNumber *int `json:"station_number"`
}

// ReportTimingCorrections is a JSON report's
// optionalData.analysis.timingCorrections: the corrections the observer entered
// when reporting, already in every time and error reported.
type ReportTimingCorrections struct {
	// Added to every time, seconds; positive when the recorded times were early.
	OffsetSeconds *float64 `json:"offset_seconds"`
	// The reason for the offset.
	OffsetReason string `json:"offset_reason"`
	// Extra error combined with each D and R error, milliseconds.
	ExtraErrorMS *float64 `json:"extra_error_ms"`
	// The reason for the extra error.
	ExtraErrorReason string `json:"extra_error_reason"`
	// Acquisition delay entered when reporting, milliseconds.
	AcquisitionDelayMS *float64 `json:"acquisition_delay_ms"`
	// Clock correction entered when reporting, milliseconds.
	ReferenceTimeToUTCOffsetMS *float64 `json:"reference_time_to_utc_offset_ms"`
	// How the extra error was combined, as written: quadrature.
	ErrorsCombined string `json:"errors_combined"`
}

// ReportTimingDetail is a JSON report's optionalData.timing beyond the video
// values: how the camera's delays were handled and how good the time base is.
type ReportTimingDetail struct {
	// How the camera's instrumental delays were dealt with, as the report writes
	// it: AppliedByTangra, AppliedToLightCurve, AcquisitionDelayApplied,
	// NotRequired, NotApplied (more may follow)
	InstrumentalDelays string `json:"instrumental_delays"`
	// The frames carry timestamps of their own (not OCR'd)
	EmbeddedTimestamps *bool `json:"embedded_timestamps"`
	// The recording's time base is reliable.
	ReliableTimeBase *bool `json:"reliable_time_base"`
	// The fit was done in time rather than in frames.
	FittedInTime *bool `json:"fitted_in_time"`
	// The timestamps come from the Windows clock.
	WindowsClockTimestamps *bool `json:"windows_clock_timestamps"`
	// Acquisition delay, milliseconds.
	AcquisitionDelayMS *float64 `json:"acquisition_delay_ms"`
	// Reference time to UTC offset, milliseconds.
	ReferenceTimeToUTCOffsetMS *float64 `json:"reference_time_to_utc_offset_ms"`
	// The delays were entered when reporting.
	DelaysEnteredAtReport *bool `json:"delays_entered_at_report"`
	// Timestamp jitter (3 sigma), milliseconds.
	TimestampJitter3sigmaMS *float64 `json:"timestamp_jitter_3sigma_ms"`
	// Timestamp jitter, frames.
	TimestampJitterFrames *float64 `json:"timestamp_jitter_frames"`
	// The camera's shutter, as written: Global, Rolling.
	Shutter string `json:"shutter"`
	// How a rolling shutter's corrections were given, as written:
	// TotalTimingCorrection, FrameCenter, ReadoutCorrection, CombinedLineDelay.
	RollingCorrections string `json:"rolling_corrections"`
	// The total timing correction as entered, milliseconds.
	TotalTimingCorrectionMS *float64 `json:"total_timing_correction_ms"`
	// The occulted star's line (y) in the frame, from 0.
	StarLine *int `json:"star_line"`
	// The recorded frame's height, in lines.
	FrameHeight *int `json:"frame_height"`
	// The frame's readout time, milliseconds.
	ReadoutTimeMS *float64 `json:"readout_time_ms"`
	// Extra error from the readout time, milliseconds, already combined with the D
	// and R errors in quadrature.
	ReadoutErrorMS *float64 `json:"readout_error_ms"`
	// Readout correction already added to the times, milliseconds.
	ReadoutCorrectionMS *float64 `json:"readout_correction_ms"`
}
