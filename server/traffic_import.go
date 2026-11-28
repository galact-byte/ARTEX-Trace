package server

import (
	"errors"
	"net/http"

	"github.com/Autumn-27/artex/traffic"
)

func (s *Server) importTrafficCapture(w http.ResponseWriter, r *http.Request) {
	tr := s.m.Traffic()
	if tr == nil {
		writeErr(w, http.StatusNotFound, "traffic disabled")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, traffic.MaxCaptureImportBytes)
	defer r.Body.Close()
	result, err := tr.ImportCapture(r.Context(), r.Body)
	if err != nil {
		var oversized *http.MaxBytesError
		switch {
		case errors.Is(err, traffic.ErrCaptureTooLarge), errors.As(err, &oversized):
			writeErr(w, http.StatusRequestEntityTooLarge, traffic.ErrCaptureTooLarge.Error())
		case errors.Is(err, traffic.ErrInvalidCapture):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, "抓包导入失败，未保存部分记录")
		}
		return
	}
	writeJSON(w, http.StatusOK, result)
}
