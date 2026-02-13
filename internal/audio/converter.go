package audio

import (
	"encoding/binary"
	"fmt"
)

// OpusDecoder Opus解码器接口（可选实现）
// 注意：ESP32发送的是Opus编码的音频，Coze可以接收Opus或PCM
// 如果Coze配置为接收PCM，则需要解码；如果配置为Opus则直接转发
type OpusDecoder interface {
	Decode(data []byte) ([]byte, error)
	Close()
}

// OpusEncoder Opus编码器接口
// 注意：Coze返回的可能是PCM，需要编码为Opus发送给ESP32
type OpusEncoder interface {
	Encode(data []byte) ([]byte, error)
	Close()
}

// AudioConverter 音频转换器
type AudioConverter struct {
	inputSampleRate  int
	outputSampleRate int
}

// NewAudioConverter 创建音频转换器
func NewAudioConverter(inputSampleRate, outputSampleRate int) *AudioConverter {
	return &AudioConverter{
		inputSampleRate:  inputSampleRate,
		outputSampleRate: outputSampleRate,
	}
}

// Resample 重采样（简单线性插值，适用于简单场景）
func (c *AudioConverter) Resample(input []byte) []byte {
	if c.inputSampleRate == c.outputSampleRate {
		return input
	}

	// 假设16位单声道PCM
	inputSamples := len(input) / 2
	ratio := float64(c.outputSampleRate) / float64(c.inputSampleRate)
	outputSamples := int(float64(inputSamples) * ratio)
	output := make([]byte, outputSamples*2)

	for i := 0; i < outputSamples; i++ {
		srcIdx := float64(i) / ratio
		srcIdxInt := int(srcIdx)
		if srcIdxInt >= inputSamples-1 {
			srcIdxInt = inputSamples - 2
		}
		if srcIdxInt < 0 {
			srcIdxInt = 0
		}

		// 线性插值
		frac := srcIdx - float64(srcIdxInt)
		sample1 := int16(binary.LittleEndian.Uint16(input[srcIdxInt*2:]))
		sample2 := int16(binary.LittleEndian.Uint16(input[(srcIdxInt+1)*2:]))
		sample := int16(float64(sample1)*(1-frac) + float64(sample2)*frac)
		binary.LittleEndian.PutUint16(output[i*2:], uint16(sample))
	}

	return output
}

// ParseBinaryV2 解析V2二进制协议
func ParseBinaryV2(data []byte) (version, msgType uint16, timestamp uint32, payload []byte, err error) {
	if len(data) < 16 {
		return 0, 0, 0, nil, fmt.Errorf("data too short for V2 protocol")
	}
	version = binary.BigEndian.Uint16(data[0:2])
	msgType = binary.BigEndian.Uint16(data[2:4])
	// reserved: data[4:8]
	timestamp = binary.BigEndian.Uint32(data[8:12])
	payloadSize := binary.BigEndian.Uint32(data[12:16])
	if len(data) < int(16+payloadSize) {
		return 0, 0, 0, nil, fmt.Errorf("data too short for payload")
	}
	payload = data[16 : 16+payloadSize]
	return
}

// ParseBinaryV3 解析V3二进制协议
func ParseBinaryV3(data []byte) (msgType uint8, payload []byte, err error) {
	if len(data) < 4 {
		return 0, nil, fmt.Errorf("data too short for V3 protocol")
	}
	msgType = data[0]
	// reserved: data[1]
	payloadSize := binary.BigEndian.Uint16(data[2:4])
	if len(data) < int(4+payloadSize) {
		return 0, nil, fmt.Errorf("data too short for payload")
	}
	payload = data[4 : 4+payloadSize]
	return
}

// EncodeBinaryV2 编码V2二进制协议
func EncodeBinaryV2(version, msgType uint16, timestamp uint32, payload []byte) []byte {
	data := make([]byte, 16+len(payload))
	binary.BigEndian.PutUint16(data[0:2], version)
	binary.BigEndian.PutUint16(data[2:4], msgType)
	// reserved: data[4:8] = 0
	binary.BigEndian.PutUint32(data[8:12], timestamp)
	binary.BigEndian.PutUint32(data[12:16], uint32(len(payload)))
	copy(data[16:], payload)
	return data
}

// EncodeBinaryV3 编码V3二进制协议
func EncodeBinaryV3(msgType uint8, payload []byte) []byte {
	data := make([]byte, 4+len(payload))
	data[0] = msgType
	// reserved: data[1] = 0
	binary.BigEndian.PutUint16(data[2:4], uint16(len(payload)))
	copy(data[4:], payload)
	return data
}
